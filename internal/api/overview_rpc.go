package api

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"connectrpc.com/connect"
	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
	"github.com/blesswinsamuel/lanpilot/internal/collector/syshealth"
	"github.com/blesswinsamuel/lanpilot/internal/sampler"
	"github.com/blesswinsamuel/lanpilot/internal/store"
)

func (s *LanpilotService) GetOverview(
	ctx context.Context,
	req *connect.Request[lanpilotv1.GetOverviewRequest],
) (*connect.Response[lanpilotv1.GetOverviewResponse], error) {
	var rates sampler.LiveRates
	if s.d.Sampler != nil {
		rates = s.d.Sampler.GetLiveRates()
	}
	total, wan, lan := liveRatesToTraffic(rates)

	from, to := req.Msg.FromUnix, req.Msg.ToUnix
	if to <= 0 {
		to = time.Now().Unix()
	}
	if from <= 0 {
		from = to - 86400
	}
	if s.d.Store != nil {
		if u, err := s.d.Store.GetOverviewUsage(from, to); err == nil {
			wan.DownloadBytes = u.WanRxBytes
			wan.UploadBytes = u.WanTxBytes
			lan.DownloadBytes = u.LanRxBytes
			lan.UploadBytes = u.LanTxBytes
			total.DownloadBytes = u.WanRxBytes + u.LanRxBytes
			total.UploadBytes = u.WanTxBytes + u.LanTxBytes
		}
	}

	return connect.NewResponse(&lanpilotv1.GetOverviewResponse{
		InterfaceName:           s.d.InterfaceName,
		LanSubnetCidr:           s.d.LANSubnetCIDR,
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
	if s.d.Checker == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("internet health checker not configured"))
	}
	health := s.d.Checker.GetOverallHealth()
	rawResults := s.d.Checker.GetTargetResults()
	var persistedOutages []store.OutageRecord
	if s.d.Store != nil {
		persistedOutages, _ = s.d.Store.GetRecentOutages(25)
	}

	targets := make([]*lanpilotv1.TargetHealth, len(rawResults))
	for i, r := range rawResults {
		targets[i] = &lanpilotv1.TargetHealth{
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
		}
	}

	outages := make([]*lanpilotv1.OutageRecord, len(persistedOutages))
	for i, o := range persistedOutages {
		var endUnix int64
		if !o.EndTime.IsZero() {
			endUnix = o.EndTime.Unix()
		}
		outages[i] = &lanpilotv1.OutageRecord{
			Id:              o.ID,
			StartUnix:       o.StartTime.Unix(),
			EndUnix:         endUnix,
			DurationSeconds: o.DurationSeconds,
			Status:          o.Status,
			Reason:          o.Reason,
		}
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
	if s.d.DBPath != "" && s.d.DBPath != ":memory:" {
		diskPath = filepath.Dir(s.d.DBPath)
	}
	sh := syshealth.ReadSystemHealthCached(diskPath, 3*time.Second)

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
	if s.d.Policy != nil {
		reloadProto = reloadStatusToProto(s.d.Policy.GetReloadStatus())
	} else {
		reloadProto = &lanpilotv1.ReloadStatus{
			DnsmasqOk:     boolPtr(false),
			DnsmasqError:  "policy manager unavailable",
			NftablesOk:    boolPtr(false),
			NftablesError: "policy manager unavailable",
		}
	}

	var unknownCount int32
	if s.d.Devices != nil {
		unknownCount = s.d.Devices.CountUnknownOnline()
	}

	var activeOverrides int32
	if s.d.Store != nil {
		if ovs, err := s.d.Store.ListActiveOverrides(time.Now()); err == nil {
			activeOverrides = int32(len(ovs))
		}
	}

	var ddnsEnabled bool
	var ddnsStatus string
	if s.d.DDNS != nil {
		ddnsEnabled, ddnsStatus = s.d.DDNS.GetSummary()
	}

	notifyEnabled := s.d.Notifier != nil && s.d.Notifier.Enabled()
	notifyFormat := ""
	if notifyEnabled {
		notifyFormat = s.d.Notifier.Format()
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
		NotifyEnabled:        notifyEnabled,
		NotifyFormat:         notifyFormat,
	}), nil
}

func (s *LanpilotService) ReloadConfig(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ReloadConfigRequest],
) (*connect.Response[lanpilotv1.ReloadConfigResponse], error) {
	if s.d.Policy == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("policy manager not configured"))
	}
	rs, err := s.d.Policy.ReloadNow()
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
	if s.d.Sampler == nil {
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
		rates := s.d.Sampler.GetLiveRates()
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

// QueryTimeSeries maps typed exact-delta SQLite tables to the TimeSeries RPC response.
// Bandwidth rates are computed accurately as bucket_bytes / bucket_seconds, fixing the
// old EAV burst-averaging bug.
func (s *LanpilotService) QueryTimeSeries(
	ctx context.Context,
	req *connect.Request[lanpilotv1.QueryTimeSeriesRequest],
) (*connect.Response[lanpilotv1.QueryTimeSeriesResponse], error) {
	if s.d.Store == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("store not configured"))
	}
	if len(req.Msg.Queries) > 50 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("too many queries (max 50)"))
	}
	toUnix := req.Msg.ToUnix
	if toUnix <= 0 {
		toUnix = time.Now().Unix()
	}
	fromUnix := req.Msg.FromUnix
	if fromUnix <= 0 {
		fromUnix = toUnix - 86400
	}
	step := int(req.Msg.StepSeconds)

	var series []*lanpilotv1.TimeSeries
	var cachedRouter []store.RouterTrafficPoint
	var loadedRouter bool
	devCache := make(map[string][]store.DeviceTrafficPoint)

	loadRouter := func() ([]store.RouterTrafficPoint, error) {
		if !loadedRouter {
			pts, err := s.d.Store.QueryRouterTraffic(fromUnix, toUnix, step)
			if err != nil {
				return nil, err
			}
			cachedRouter = pts
			loadedRouter = true
		}
		return cachedRouter, nil
	}
	loadDevice := func(ip string) ([]store.DeviceTrafficPoint, error) {
		if pts, ok := devCache[ip]; ok {
			return pts, nil
		}
		pts, err := s.d.Store.QueryDeviceTraffic(ip, fromUnix, toUnix, step)
		if err != nil {
			return nil, err
		}
		devCache[ip] = pts
		return pts, nil
	}

	for _, q := range req.Msg.Queries {
		dir := q.MatchLabels["direction"]
		switch q.MetricName {
		case "wan_traffic_bytes_rate", "lan_traffic_bytes_rate", "traffic_bytes_rate",
			"wan_traffic_packets_rate", "lan_traffic_packets_rate", "traffic_packets_rate":
			pts, err := loadRouter()
			if err != nil {
				return nil, connect.NewError(connect.CodeInternal, err)
			}
			out := make([]*lanpilotv1.TimeSeriesPoint, len(pts))
			for i, p := range pts {
				sec := float64(max(p.BucketSeconds, 1))
				var val uint64
				switch q.MetricName {
				case "wan_traffic_bytes_rate":
					if dir == "egress" {
						val = p.WanTxBytes
					} else {
						val = p.WanRxBytes
					}
				case "lan_traffic_bytes_rate":
					if dir == "egress" {
						val = p.LanTxBytes
					} else {
						val = p.LanRxBytes
					}
				case "traffic_bytes_rate":
					if dir == "egress" {
						val = p.WanTxBytes + p.LanTxBytes
					} else {
						val = p.WanRxBytes + p.LanRxBytes
					}
				case "wan_traffic_packets_rate":
					if dir == "egress" {
						val = p.WanTxPackets
					} else {
						val = p.WanRxPackets
					}
				case "lan_traffic_packets_rate":
					if dir == "egress" {
						val = p.LanTxPackets
					} else {
						val = p.LanRxPackets
					}
				case "traffic_packets_rate":
					if dir == "egress" {
						val = p.WanTxPackets + p.LanTxPackets
					} else {
						val = p.WanRxPackets + p.LanRxPackets
					}
				}
				v := float64(val) / sec
				out[i] = &lanpilotv1.TimeSeriesPoint{TimestampUnix: p.TimestampUnix, Value: v, MinValue: v, MaxValue: v}
			}
			series = append(series, &lanpilotv1.TimeSeries{
				MetricName: q.MetricName,
				Labels:     map[string]string{"direction": dir},
				Points:     out,
			})

		case "device_wan_bytes_rate", "device_lan_bytes_rate", "device_traffic_bytes_rate":
			ip := q.MatchLabels["ip"]
			pts, err := loadDevice(ip)
			if err != nil {
				return nil, connect.NewError(connect.CodeInternal, err)
			}
			out := make([]*lanpilotv1.TimeSeriesPoint, len(pts))
			for i, p := range pts {
				sec := float64(max(p.BucketSeconds, 1))
				var val uint64
				switch q.MetricName {
				case "device_wan_bytes_rate":
					if dir == "egress" {
						val = p.WanTxBytes
					} else {
						val = p.WanRxBytes
					}
				case "device_lan_bytes_rate":
					if dir == "egress" {
						val = p.LanTxBytes
					} else {
						val = p.LanRxBytes
					}
				case "device_traffic_bytes_rate":
					if dir == "egress" {
						val = p.WanTxBytes + p.LanTxBytes
					} else {
						val = p.WanRxBytes + p.LanRxBytes
					}
				}
				v := float64(val) / sec
				out[i] = &lanpilotv1.TimeSeriesPoint{TimestampUnix: p.TimestampUnix, Value: v, MinValue: v, MaxValue: v}
			}
			series = append(series, &lanpilotv1.TimeSeries{
				MetricName: q.MetricName,
				Labels:     map[string]string{"ip": ip, "direction": dir},
				Points:     out,
			})

		case "internet_status":
			pts, err := s.d.Store.QueryInternetStatusSeries("status", fromUnix, toUnix, step)
			if err != nil {
				return nil, connect.NewError(connect.CodeInternal, err)
			}
			series = append(series, &lanpilotv1.TimeSeries{
				MetricName: q.MetricName,
				Labels:     map[string]string{},
				Points:     statusPointsToProto(pts),
			})

		case "internet_latency_seconds", "internet_jitter_seconds", "internet_packet_loss_ratio":
			field := "latency_seconds"
			if q.MetricName == "internet_jitter_seconds" {
				field = "jitter_seconds"
			} else if q.MetricName == "internet_packet_loss_ratio" {
				field = "loss_ratio"
			}
			target := q.MatchLabels["target"]
			groups, err := s.d.Store.QueryTargetProbeSeries(field, target, fromUnix, toUnix, step)
			if err != nil {
				return nil, connect.NewError(connect.CodeInternal, err)
			}
			for _, g := range groups {
				series = append(series, &lanpilotv1.TimeSeries{
					MetricName: q.MetricName,
					Labels:     map[string]string{"target": g.Target, "type": g.ProbeType},
					Points:     statusPointsToProto(g.Points),
				})
			}

		case "connected_devices_count":
			pts, err := loadRouter()
			if err != nil {
				return nil, connect.NewError(connect.CodeInternal, err)
			}
			out := make([]*lanpilotv1.TimeSeriesPoint, len(pts))
			for i, p := range pts {
				v := float64(p.ActiveDevices)
				out[i] = &lanpilotv1.TimeSeriesPoint{TimestampUnix: p.TimestampUnix, Value: v, MinValue: v, MaxValue: v}
			}
			series = append(series, &lanpilotv1.TimeSeries{
				MetricName: q.MetricName,
				Labels:     map[string]string{},
				Points:     out,
			})
		}
	}

	return connect.NewResponse(&lanpilotv1.QueryTimeSeriesResponse{Series: series}), nil
}

func statusPointsToProto(pts []store.StatusSeriesPoint) []*lanpilotv1.TimeSeriesPoint {
	out := make([]*lanpilotv1.TimeSeriesPoint, len(pts))
	for i, p := range pts {
		out[i] = &lanpilotv1.TimeSeriesPoint{
			TimestampUnix: p.TimestampUnix,
			Value:         p.Value,
			MinValue:      p.MinValue,
			MaxValue:      p.MaxValue,
		}
	}
	return out
}

func (s *LanpilotService) GetTopTalkers(
	ctx context.Context,
	req *connect.Request[lanpilotv1.GetTopTalkersRequest],
) (*connect.Response[lanpilotv1.GetTopTalkersResponse], error) {
	if s.d.Store == nil {
		return connect.NewResponse(&lanpilotv1.GetTopTalkersResponse{}), nil
	}
	toUnix := req.Msg.ToUnix
	if toUnix <= 0 {
		toUnix = time.Now().Unix()
	}
	fromUnix := req.Msg.FromUnix
	if fromUnix <= 0 {
		fromUnix = toUnix - 86400
	}
	raw, err := s.d.Store.GetTopTalkers(fromUnix, toUnix, int(req.Msg.Limit), req.Msg.WanOnly)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	var hostnames map[string]string
	if s.d.Devices != nil {
		hostnames = s.d.Devices.HostnameMap()
	}
	out := make([]*lanpilotv1.TopTalker, len(raw))
	for i, t := range raw {
		out[i] = &lanpilotv1.TopTalker{
			IpAddr:           t.IP,
			Hostname:         hostnames[t.IP],
			WanDownloadBytes: t.WanRxBytes,
			WanUploadBytes:   t.WanTxBytes,
			LanDownloadBytes: t.LanRxBytes,
			LanUploadBytes:   t.LanTxBytes,
		}
	}
	return connect.NewResponse(&lanpilotv1.GetTopTalkersResponse{Talkers: out}), nil
}
