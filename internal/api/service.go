package api

import (
	"context"
	"log"
	"regexp"
	"strings"
	"time"

	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
	"github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1/lanpilotv1connect"
	"github.com/blesswinsamuel/lanpilot/internal/lanpilot"
	"github.com/blesswinsamuel/lanpilot/internal/lanpilot/ddns"
	"github.com/blesswinsamuel/lanpilot/internal/networkmgr"
	"github.com/blesswinsamuel/lanpilot/internal/tsdb"
)

var nonSlugRe = regexp.MustCompile(`[^a-z0-9._-]+`)

func slugifyID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-._")
	return s
}

func boolPtr(v bool) *bool { return &v }

type LanpilotService struct {
	lanpilotv1connect.UnimplementedLanpilotServiceHandler

	interfaceName string
	lanSubnetCIDR string

	ebpfCollector   *lanpilot.EbpfCollector
	arpCollector    *lanpilot.ArpCollector
	internetChecker *lanpilot.InternetChecker
	tsdbDB          *tsdb.DB
	sampler         *tsdb.Sampler
	dhcpReader      lanpilot.DHCPLeaseReader
	ddnsManager     *ddns.Manager
	networkMgr      *networkmgr.Manager
	authManager     *AuthManager
	dbPath          string
}

func NewLanpilotService(
	ifaceName string,
	lanSubnet string,
	ebpf *lanpilot.EbpfCollector,
	arp *lanpilot.ArpCollector,
	checker *lanpilot.InternetChecker,
	db *tsdb.DB,
	sampler *tsdb.Sampler,
	dhcpReader lanpilot.DHCPLeaseReader,
	ddnsMgr *ddns.Manager,
	networkMgr *networkmgr.Manager,
) *LanpilotService {
	return &LanpilotService{
		interfaceName:   ifaceName,
		lanSubnetCIDR:   lanSubnet,
		ebpfCollector:   ebpf,
		arpCollector:    arp,
		internetChecker: checker,
		tsdbDB:          db,
		sampler:         sampler,
		dhcpReader:      dhcpReader,
		ddnsManager:     ddnsMgr,
		networkMgr:      networkMgr,
	}
}

func (s *LanpilotService) SetAuthManager(am *AuthManager) { s.authManager = am }
func (s *LanpilotService) SetDBPath(path string)           { s.dbPath = path }

func reloadStatusToProto(rs networkmgr.ReloadStatus) *lanpilotv1.ReloadStatus {
	var lastUnix int64
	if !rs.LastReloadTime.IsZero() {
		lastUnix = rs.LastReloadTime.Unix()
	}
	return &lanpilotv1.ReloadStatus{
		DnsmasqOk:      boolPtr(rs.DnsmasqOK),
		DnsmasqError:   rs.DnsmasqError,
		NftablesOk:     boolPtr(rs.NftablesOK),
		NftablesError:  rs.NftablesError,
		LastReloadUnix: lastUnix,
		ConfigError:    rs.ConfigError,
	}
}

func liveRatesToTraffic(rates tsdb.LiveRates) (total, wan, lan *lanpilotv1.DirectionalTraffic) {
	total = &lanpilotv1.DirectionalTraffic{
		DownloadBytes:         rates.TotalDownloadBytes,
		UploadBytes:           rates.TotalUploadBytes,
		DownloadPackets:       rates.TotalDownloadPackets,
		UploadPackets:         rates.TotalUploadPackets,
		DownloadBytesPerSec:   rates.DownloadBytesPerSec,
		UploadBytesPerSec:     rates.UploadBytesPerSec,
		DownloadPacketsPerSec: rates.DownloadPacketsPerSec,
		UploadPacketsPerSec:   rates.UploadPacketsPerSec,
	}
	wan = &lanpilotv1.DirectionalTraffic{
		DownloadBytes:         rates.TotalWanDownloadBytes,
		UploadBytes:           rates.TotalWanUploadBytes,
		DownloadPackets:       rates.TotalWanDownloadPackets,
		UploadPackets:         rates.TotalWanUploadPackets,
		DownloadBytesPerSec:   rates.WanDownloadBytesPerSec,
		UploadBytesPerSec:     rates.WanUploadBytesPerSec,
		DownloadPacketsPerSec: rates.WanDownloadPacketsPerSec,
		UploadPacketsPerSec:   rates.WanUploadPacketsPerSec,
	}
	lan = &lanpilotv1.DirectionalTraffic{
		DownloadBytes:         rates.TotalLanDownloadBytes,
		UploadBytes:           rates.TotalLanUploadBytes,
		DownloadPackets:       rates.TotalLanDownloadPackets,
		UploadPackets:         rates.TotalLanUploadPackets,
		DownloadBytesPerSec:   rates.LanDownloadBytesPerSec,
		UploadBytesPerSec:     rates.LanUploadBytesPerSec,
		DownloadPacketsPerSec: rates.LanDownloadPacketsPerSec,
		UploadPacketsPerSec:   rates.LanUploadPacketsPerSec,
	}
	return
}

func (s *LanpilotService) recordAudit(action, target, details string) {
	if s.tsdbDB == nil {
		return
	}
	actor := "open"
	if s.authManager != nil && s.authManager.Enabled() {
		actor = "admin"
	}
	if err := s.tsdbDB.RecordAudit(actor, action, target, details); err != nil {
		log.Printf("warn: failed to write audit log: %v", err)
	}
}

// StartPolicyLoop periodically expires overrides and re-evaluates recurring schedules.
func (s *LanpilotService) StartPolicyLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if s.tsdbDB != nil && s.tsdbDB.HasExpiredOverrides(now) {
				if n, err := s.tsdbDB.PurgeExpiredOverrides(now); err == nil && n > 0 {
					log.Printf("info: expired %d runtime override(s)", n)
				}
			}
			if s.networkMgr != nil {
				if err := s.networkMgr.ApplyRuntimeChanges(); err != nil {
					log.Printf("warn: policy loop reload failed: %v", err)
				}
			}
		}
	}
}
