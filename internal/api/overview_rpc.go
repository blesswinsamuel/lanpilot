package api

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect"
	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
	"github.com/blesswinsamuel/lanpilot/internal/lanpilot"
	"github.com/blesswinsamuel/lanpilot/internal/tsdb"
)

func (s *LanpilotService) GetOverview(
	ctx context.Context,
	req *connect.Request[lanpilotv1.GetOverviewRequest],
) (*connect.Response[lanpilotv1.GetOverviewResponse], error) {
	var rates tsdb.LiveRates
	if s.sampler != nil {
		rates = s.sampler.GetLiveRates()
	}
	total, wan, lan := liveRatesToTraffic(rates)

	from := req.Msg.FromUnix
	to := req.Msg.ToUnix
	if to <= 0 {
		to = time.Now().Unix()
	}
	if from <= 0 {
		from = to - 86400
	}

	if s.tsdbDB != nil {
		if ovUsage, err := s.tsdbDB.GetOverviewUsageByPeriod(from, to); err == nil && ovUsage != nil {
			total.DownloadBytes = ovUsage.TotalDownloadBytes
			total.UploadBytes = ovUsage.TotalUploadBytes
			wan.DownloadBytes = ovUsage.WanDownloadBytes
			wan.UploadBytes = ovUsage.WanUploadBytes
			lan.DownloadBytes = ovUsage.LanDownloadBytes
			lan.UploadBytes = ovUsage.LanUploadBytes
		}
	}

	return connect.NewResponse(&lanpilotv1.GetOverviewResponse{
		InterfaceName:           s.interfaceName,
		LanSubnetCidr:           s.lanSubnetCIDR,
		InternetIsUp:            rates.InternetIsUp,
		InternetLatencySeconds:  rates.InternetLatencySeconds,
		InternetStatus:          rates.InternetStatus,
		InternetPacketLossRatio: rates.InternetPacketLossRatio,
		InternetJitterSeconds:   rates.InternetJitterSeconds,
		ConnectedDevicesCount:   rates.ConnectedDevicesCount,
		Total:                   total,
		Wan:                     wan,
		Lan:                     lan,
	}), nil
}

func (s *LanpilotService) GetInternetHealth(
	ctx context.Context,
	req *connect.Request[lanpilotv1.GetInternetHealthRequest],
) (*connect.Response[lanpilotv1.GetInternetHealthResponse], error) {
	if s.internetChecker == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("internet health checker not configured"))
	}
	health := s.internetChecker.GetOverallHealth()
	rawResults := s.internetChecker.GetTargetResults()
	var persistedOutages []tsdb.OutageRecord
	if s.tsdbDB != nil {
		persistedOutages, _ = s.tsdbDB.GetRecentOutages(25)
	}

	targets := make([]*lanpilotv1.TargetHealth, 0, len(rawResults))
	for _, r := range rawResults {
		targets = append(targets, &lanpilotv1.TargetHealth{
			Name:              r.Target.Name,
			Target:            r.Target.Target,
			ProbeType:         string(r.Target.Type),
			IsUp:              r.IsUp,
			LatencySeconds:    r.Latency.Seconds(),
			MinLatencySeconds: r.MinLatency.Seconds(),
			MaxLatencySeconds: r.MaxLatency.Seconds(),
			AvgLatencySeconds: r.AvgLatency.Seconds(),
			JitterSeconds:     r.Jitter.Seconds(),
			PacketLossRatio:   r.PacketLossRatio,
			LastError:         r.LastError,
			LastCheckedUnix:   r.Timestamp.Unix(),
		})
	}

	outages := make([]*lanpilotv1.OutageRecord, 0, len(persistedOutages))
	for _, o := range persistedOutages {
		var endUnix int64
		if !o.EndTime.IsZero() {
			endUnix = o.EndTime.Unix()
		}
		outages = append(outages, &lanpilotv1.OutageRecord{
			Id:              o.ID,
			StartUnix:       o.StartTime.Unix(),
			EndUnix:         endUnix,
			DurationSeconds: o.DurationSeconds,
			Status:          o.Status,
			Reason:          o.Reason,
		})
	}

	return connect.NewResponse(&lanpilotv1.GetInternetHealthResponse{
		OverallStatus:          health.Status,
		OverallIsUp:            health.IsUp,
		OverallLatencySeconds:  health.LatencySeconds,
		OverallPacketLossRatio: health.PacketLossRatio,
		OverallJitterSeconds:   health.JitterSeconds,
		Targets:                targets,
		RecentOutages:          outages,
	}), nil
}

func (s *LanpilotService) GetSystemHealth(
	ctx context.Context,
	req *connect.Request[lanpilotv1.GetSystemHealthRequest],
) (*connect.Response[lanpilotv1.GetSystemHealthResponse], error) {
	diskPath := "/"
	if s.dbPath != "" && s.dbPath != ":memory:" {
		diskPath = filepath.Dir(s.dbPath)
	}
	sh := lanpilot.ReadSystemHealthCached(diskPath, 3*time.Second)

	ifaces := make([]*lanpilotv1.InterfaceStatus, len(sh.Interfaces))
	for i, ifc := range sh.Interfaces {
		ifaces[i] = &lanpilotv1.InterfaceStatus{
			Name:      ifc.Name,
			OperState: ifc.OperState,
			SpeedMbps: ifc.SpeedMbps,
			Mac:       ifc.MAC,
		}
	}

	var reloadProto *lanpilotv1.ReloadStatus
	if s.networkMgr != nil {
		reloadProto = reloadStatusToProto(s.networkMgr.GetReloadStatus())
	} else {
		reloadProto = &lanpilotv1.ReloadStatus{
			DnsmasqOk:     boolPtr(false),
			DnsmasqError:  "network manager unavailable",
			NftablesOk:    boolPtr(false),
			NftablesError: "network manager unavailable",
		}
	}

	var unknownCount int32
	if s.arpCollector != nil && s.networkMgr != nil {
		cfgDevs := s.networkMgr.GetDevices()
		cfgMACs := make(map[string]bool, len(cfgDevs))
		cfgIPs := make(map[string]bool, len(cfgDevs))
		for _, cd := range cfgDevs {
			if cd.MAC != "" {
				cfgMACs[strings.ToLower(cd.MAC)] = true
			}
			if cd.IP != "" {
				cfgIPs[cd.IP] = true
			}
		}
		seen := make(map[string]bool)
		for _, d := range s.arpCollector.GetDevices() {
			if !d.IsValid {
				continue
			}
			mac := strings.ToLower(d.HWAddr)
			if mac != "" && seen[mac] {
				continue
			}
			if mac != "" {
				seen[mac] = true
			}
			if !cfgMACs[mac] && !cfgIPs[d.IPAddr] {
				unknownCount++
			}
		}
	}

	var activeOverrides int32
	if s.tsdbDB != nil {
		if ovs, err := s.tsdbDB.ListActiveOverrides(time.Now()); err == nil {
			activeOverrides = int32(len(ovs))
		}
	}

	var ddnsEnabled bool
	var ddnsStatus string
	if s.ddnsManager != nil {
		ddnsEnabled, ddnsStatus = s.ddnsManager.GetSummary()
	}

	return connect.NewResponse(&lanpilotv1.GetSystemHealthResponse{
		Load_1:               sh.Load1,
		Load_5:               sh.Load5,
		Load_15:              sh.Load15,
		UptimeSeconds:        sh.UptimeSeconds,
		MemTotalBytes:        sh.MemTotalBytes,
		MemAvailBytes:        sh.MemAvailBytes,
		DiskTotalBytes:       sh.DiskTotalBytes,
		DiskAvailBytes:       sh.DiskAvailBytes,
		TempCelsius:          sh.TempCelsius,
		Interfaces:           ifaces,
		ReloadStatus:         reloadProto,
		UnknownDevicesCount:  unknownCount,
		ActiveOverridesCount: activeOverrides,
		DdnsEnabled:          ddnsEnabled,
		DdnsStatus:           ddnsStatus,
	}), nil
}

func (s *LanpilotService) ReloadConfig(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ReloadConfigRequest],
) (*connect.Response[lanpilotv1.ReloadConfigResponse], error) {
	if s.networkMgr == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("network manager not configured"))
	}
	rs, err := s.networkMgr.ReloadNow()
	if err != nil {
		s.recordAudit("reload_config", "system", "error: "+err.Error())
	} else {
		s.recordAudit("reload_config", "system", "ok")
	}
	resp := &lanpilotv1.ReloadConfigResponse{
		Success:      err == nil,
		ReloadStatus: reloadStatusToProto(rs),
	}
	if err != nil {
		resp.ErrorMessage = err.Error()
	}
	return connect.NewResponse(resp), nil
}

func (s *LanpilotService) StreamLiveStats(
	ctx context.Context,
	req *connect.Request[lanpilotv1.StreamLiveStatsRequest],
	stream *connect.ServerStream[lanpilotv1.LiveStatsResponse],
) error {
	if s.sampler == nil {
		return connect.NewError(connect.CodeUnavailable, errors.New("stats sampler not configured"))
	}
	interval := time.Duration(req.Msg.IntervalMs) * time.Millisecond
	if interval < 500*time.Millisecond {
		interval = time.Second
	}
	if interval > 60*time.Second {
		interval = 60 * time.Second
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	sendStats := func() error {
		rates := s.sampler.GetLiveRates()
		total, wan, lan := liveRatesToTraffic(rates)
		return stream.Send(&lanpilotv1.LiveStatsResponse{
			TimestampUnix:           time.Now().Unix(),
			InternetIsUp:            rates.InternetIsUp,
			InternetLatencySeconds:  rates.InternetLatencySeconds,
			InternetStatus:          rates.InternetStatus,
			InternetPacketLossRatio: rates.InternetPacketLossRatio,
			InternetJitterSeconds:   rates.InternetJitterSeconds,
			ConnectedDevicesCount:   rates.ConnectedDevicesCount,
			Total:                   total,
			Wan:                     wan,
			Lan:                     lan,
		})
	}

	if err := sendStats(); err != nil {
		return err
	}
	for {
		select {
		case <-ticker.C:
			if err := sendStats(); err != nil {
				return err
			}
		case <-ctx.Done():
			return nil
		}
	}
}

func (s *LanpilotService) QueryTimeSeries(
	ctx context.Context,
	req *connect.Request[lanpilotv1.QueryTimeSeriesRequest],
) (*connect.Response[lanpilotv1.QueryTimeSeriesResponse], error) {
	if s.tsdbDB == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("time-series database not configured"))
	}
	if len(req.Msg.Queries) > 50 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("too many queries (max 50)"))
	}
	from := time.Unix(req.Msg.FromUnix, 0)
	to := time.Unix(req.Msg.ToUnix, 0)
	if req.Msg.ToUnix <= 0 {
		to = time.Now()
	}
	if req.Msg.FromUnix <= 0 {
		from = to.Add(-24 * time.Hour)
	}

	queries := make([]tsdb.TimeSeriesQuerySpec, 0, len(req.Msg.Queries))
	for _, q := range req.Msg.Queries {
		queries = append(queries, tsdb.TimeSeriesQuerySpec{
			MetricName:  q.MetricName,
			MatchLabels: q.MatchLabels,
		})
	}

	results, err := s.tsdbDB.QueryRanges(queries, from, to, int(req.Msg.StepSeconds))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	seriesList := make([]*lanpilotv1.TimeSeries, 0, len(results))
	for _, res := range results {
		points := make([]*lanpilotv1.TimeSeriesPoint, 0, len(res.Points))
		for _, pt := range res.Points {
			points = append(points, &lanpilotv1.TimeSeriesPoint{
				TimestampUnix: pt.TimestampUnix,
				Value:         pt.Value,
				MinValue:      pt.MinValue,
				MaxValue:      pt.MaxValue,
			})
		}
		seriesList = append(seriesList, &lanpilotv1.TimeSeries{
			MetricName: res.MetricName,
			Labels:     res.Labels,
			Points:     points,
		})
	}

	return connect.NewResponse(&lanpilotv1.QueryTimeSeriesResponse{Series: seriesList}), nil
}
