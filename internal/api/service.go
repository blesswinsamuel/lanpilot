package api

import (
	"regexp"
	"strings"

	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
	"github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1/lanpilotv1connect"
	"github.com/blesswinsamuel/lanpilot/internal/auth"
	"github.com/blesswinsamuel/lanpilot/internal/collector/dhcp"
	"github.com/blesswinsamuel/lanpilot/internal/ddns"
	"github.com/blesswinsamuel/lanpilot/internal/device"
	"github.com/blesswinsamuel/lanpilot/internal/events"
	"github.com/blesswinsamuel/lanpilot/internal/notify"
	"github.com/blesswinsamuel/lanpilot/internal/policy"
	"github.com/blesswinsamuel/lanpilot/internal/probe"
	"github.com/blesswinsamuel/lanpilot/internal/sampler"
	"github.com/blesswinsamuel/lanpilot/internal/store"
)

var nonSlugRe = regexp.MustCompile(`[^a-z0-9._-]+`)

func slugifyID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = nonSlugRe.ReplaceAllString(s, "-")
	return strings.Trim(s, "-._")
}

func boolPtr(v bool) *bool { return &v }

// Deps bundles all domain services injected into the Connect-RPC handler layer.
type Deps struct {
	InterfaceName   string
	LANSubnetCIDR   string
	DBPath          string
	Store           *store.Store
	Sampler         *sampler.Sampler
	Devices         *device.Service
	DHCP            dhcp.DHCPLeaseReader
	Checker         *probe.InternetChecker
	DDNS            *ddns.Manager
	Policy          *policy.Manager
	PolicyScheduler *policy.Scheduler
	Auth            *auth.Manager
	Bus             *events.Bus
	Notifier        *notify.Notifier
}

// LanpilotService is a thin Connect-RPC transport adapter delegating to domain services.
type LanpilotService struct {
	lanpilotv1connect.UnimplementedLanpilotServiceHandler
	d Deps
}

func NewLanpilotService(d Deps) *LanpilotService {
	return &LanpilotService{d: d}
}

func reloadStatusToProto(rs policy.ReloadStatus) *lanpilotv1.ReloadStatus {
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

func liveRatesToTraffic(rates sampler.LiveRates) (total, wan, lan *lanpilotv1.DirectionalTraffic) {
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
	if s.d.Store == nil {
		return
	}
	actor := "open"
	if s.d.Auth != nil && s.d.Auth.Enabled() {
		actor = "admin"
	}
	_ = s.d.Store.RecordAudit(actor, action, target, details)
}
