package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1/lanpilotv1connect"
	"github.com/blesswinsamuel/lanpilot/internal/api"
	"github.com/blesswinsamuel/lanpilot/internal/auth"
	"github.com/blesswinsamuel/lanpilot/internal/collector/dhcp"
	"github.com/blesswinsamuel/lanpilot/internal/collector/ebpf"
	"github.com/blesswinsamuel/lanpilot/internal/collector/neigh"
	"github.com/blesswinsamuel/lanpilot/internal/config"
	"github.com/blesswinsamuel/lanpilot/internal/ddns"
	"github.com/blesswinsamuel/lanpilot/internal/device"
	"github.com/blesswinsamuel/lanpilot/internal/events"
	"github.com/blesswinsamuel/lanpilot/internal/notify"
	"github.com/blesswinsamuel/lanpilot/internal/policy"
	"github.com/blesswinsamuel/lanpilot/internal/probe"
	"github.com/blesswinsamuel/lanpilot/internal/sampler"
	"github.com/blesswinsamuel/lanpilot/internal/store"
	"github.com/blesswinsamuel/lanpilot/internal/web"
	"github.com/rs/cors"
	"golang.org/x/sync/errgroup"
)

func setupDDNS(cfg config.DDNSConfig, st *store.Store, bus *events.Bus) *ddns.Manager {
	var provider ddns.Provider
	switch cfg.Provider {
	case "cloudflare":
		p, err := ddns.NewCloudflareProvider(ddns.CloudflareConfig{
			APIToken: cfg.CloudflareAPIToken,
			ZoneID:   cfg.CloudflareZoneID,
			Proxied:  cfg.CloudflareProxied,
		})
		if err != nil {
			slog.Warn("cloudflare DDNS init failed", "err", err)
		} else {
			provider = p
		}
	case "duckdns":
		p, err := ddns.NewDuckDNSProvider(ddns.DuckDNSConfig{Token: cfg.DuckDNSToken})
		if err != nil {
			slog.Warn("duckdns init failed", "err", err)
		} else {
			provider = p
		}
	case "generic_http", "generic":
		p, err := ddns.NewGenericProvider(ddns.GenericConfig{
			URLTemplate: cfg.GenericURLTemplate,
			HTTPMethod:  cfg.GenericHTTPMethod,
		})
		if err != nil {
			slog.Warn("generic DDNS init failed", "err", err)
		} else {
			provider = p
		}
	default:
		if cfg.Provider != "" {
			slog.Warn("unknown DDNS provider", "provider", cfg.Provider)
		}
	}

	return ddns.NewManager(ddns.ManagerConfig{
		Enabled:   cfg.Enabled && provider != nil,
		Provider:  provider,
		Detector:  ddns.NewDetector(ddns.DetectorConfig{Source: cfg.IPSource}),
		Domains:   cfg.Domains,
		Interval:  cfg.CheckInterval,
		CheckIPv4: cfg.CheckIPv4,
		CheckIPv6: cfg.CheckIPv6,
		Store:     st,
		Bus:       bus,
	})
}

// Run starts all collectors, domain services, background workers, and the HTTP server,
// shutting down every goroutine cleanly before closing SQLite and detaching eBPF.
func Run(ctx context.Context, cfg config.Config) error {
	iface, err := net.InterfaceByName(cfg.InterfaceName)
	if err != nil {
		return fmt.Errorf("lookup network iface %q: %w", cfg.InterfaceName, err)
	}

	checkTargets, err := probe.ParseTargetConfigs(cfg.CheckTargets)
	if err != nil {
		return fmt.Errorf("invalid INTERNET_CHECK_TARGETS: %w", err)
	}

	ebpfCol := ebpf.NewEbpfCollector()
	ebpfCol.SetLANSubnet(cfg.LANSubnetIP, cfg.LANSubnetMask)
	if err := ebpfCol.Load(); err != nil {
		return fmt.Errorf("load ebpf collector: %w", err)
	}
	defer ebpfCol.Close()
	if err := ebpfCol.Attach(iface); err != nil {
		return fmt.Errorf("attach ebpf collector to %q: %w", iface.Name, err)
	}
	slog.Info("attached eBPF collector", "interface", iface.Name, "index", iface.Index)

	if cfg.DBPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0750); err != nil {
			return fmt.Errorf("create DB directory: %w", err)
		}
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open store at %s: %w", cfg.DBPath, err)
	}
	defer func() {
		if cerr := st.Close(); cerr != nil {
			slog.Warn("store close error", "err", cerr)
		}
	}()

	bus := events.NewBus()
	bus.SetRecorder(st)

	notifier := notify.New(notify.WebhookConfig{
		URL:    cfg.NotifyWebhookURL,
		Format: cfg.NotifyFormat,
	})

	arpCol := neigh.NewArpCollector("/proc/net/arp")
	arpCol.SetCacheTTL(2 * time.Second)
	dhcpReader := dhcp.NewDHCPLeaseReader(cfg.DHCPLeasesFile)
	checker := probe.NewInternetChecker(cfg.CheckInterval, checkTargets, st, bus)
	smp := sampler.New(st, ebpfCol, arpCol, checker, bus, cfg.SampleInterval)
	ddnsMgr := setupDDNS(cfg.DDNS, st, bus)

	// Wire OverridesProvider BEFORE constructing/applying policy so restarts never flush active overrides.
	overridesProvider := func(devices []policy.Device) []policy.TagOverride {
		now := time.Now()
		schedules, _ := st.ListSchedules()
		overrides, _ := st.ListActiveOverrides(now)
		return policy.ComputeTagOverrides(now, devices, schedules, overrides)
	}
	policyMgr, err := policy.NewManager(policy.Options{
		DevicesPath:          cfg.DevicesConfigPath,
		DnsmasqDhcpHostsPath: cfg.DnsmasqDhcpHostsPath,
		DnsmasqHostsPath:     cfg.DnsmasqHostsPath,
		DnsmasqAddressesPath: cfg.DnsmasqAddressesPath,
		NftablesSetsPath:     cfg.NftablesSetsPath,
		NftablesTable:        cfg.NftablesTable,
		OverridesProvider:    overridesProvider,
		Bus:                  bus,
	})
	if err != nil {
		slog.Warn("policy manager unavailable", "err", err)
	}

	var policyScheduler *policy.Scheduler
	if policyMgr != nil {
		if err := policyMgr.ApplyRuntimeChanges(); err != nil {
			slog.Warn("initial policy apply failed", "err", err)
		}
		policyScheduler = policy.NewScheduler(st, policyMgr)
		smp.SetKnownDeviceChecker(func(mac, ip string) bool {
			for _, d := range policyMgr.GetDevices() {
				if (mac != "" && strings.EqualFold(d.MAC, mac)) || (ip != "" && d.IP == ip) {
					return true
				}
			}
			return false
		})
	}

	deviceSvc := device.NewService(arpCol, dhcpReader, st, smp, policyMgr)

	authMgr, err := auth.NewManager(
		cfg.AuthPassword,
		cfg.AuthAPIToken,
		cfg.AuthSessionSecret,
		st,
		lanpilotv1connect.LanpilotServiceGetAuthStatusProcedure,
		lanpilotv1connect.LanpilotServiceLoginProcedure,
		lanpilotv1connect.LanpilotServiceLogoutProcedure,
	)
	if err != nil {
		return fmt.Errorf("invalid auth config: %w", err)
	}
	if authMgr.Enabled() {
		slog.Info("password authentication enabled")
	} else {
		slog.Warn("AUTH_PASSWORD / AUTH_PASSWORD_FILE not set; running without authentication")
	}

	svc := api.NewLanpilotService(api.Deps{
		InterfaceName:   iface.Name,
		LANSubnetCIDR:   cfg.LANSubnetCIDR,
		DBPath:          cfg.DBPath,
		Store:           st,
		Sampler:         smp,
		Devices:         deviceSvc,
		DHCP:            dhcpReader,
		Checker:         checker,
		DDNS:            ddnsMgr,
		Policy:          policyMgr,
		PolicyScheduler: policyScheduler,
		Auth:            authMgr,
		Bus:             bus,
		Notifier:        notifier,
	})

	rpcPath, rpcHandler := lanpilotv1connect.NewLanpilotServiceHandler(
		svc,
		connect.WithCompressMinBytes(rpcGzipMinBytes),
	)
	protectedRPC := gzipMiddleware(authMgr.WrapHTTP(rpcHandler))

	corsHandler := cors.New(cors.Options{
		AllowedOrigins:   cfg.AllowedOrigins,
		AllowCredentials: len(cfg.AllowedOrigins) > 0,
		AllowedMethods:   []string{"GET", "POST", "OPTIONS"},
		AllowedHeaders: []string{
			"Accept-Encoding",
			"Content-Encoding",
			"Content-Type",
			"Authorization",
			"Connect-Protocol-Version",
			"Connect-Timeout-Ms",
			"Connect-Accept-Encoding",
			"Connect-Content-Encoding",
			"Grpc-Timeout",
			"X-Grpc-Web",
			"X-User-Agent",
		},
		ExposedHeaders: []string{
			"Content-Encoding",
			"Connect-Content-Encoding",
			"Grpc-Status",
			"Grpc-Message",
			"Grpc-Status-Details-Bin",
		},
	})

	mux := http.NewServeMux()
	mux.Handle(rpcPath, protectedRPC)
	mux.Handle("/", web.Handler())

	server := &http.Server{
		Addr:              net.JoinHostPort(cfg.Host, cfg.Port),
		Handler:           corsHandler.Handler(mux),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	g, gCtx := errgroup.WithContext(ctx)

	st.StartRetentionWorker(gCtx, time.Hour, cfg.RawRetention, cfg.Retention)

	g.Go(func() error {
		checker.Run(gCtx)
		return nil
	})
	g.Go(func() error {
		smp.Run(gCtx)
		return nil
	})
	if ddnsMgr != nil && cfg.DDNS.Enabled {
		g.Go(func() error {
			ddnsMgr.Start(gCtx)
			return nil
		})
	}
	if notifier != nil && notifier.Enabled() {
		g.Go(func() error {
			notifier.Run(gCtx, bus)
			return nil
		})
	}
	if policyMgr != nil {
		if err := policyMgr.StartWatcher(gCtx); err != nil {
			slog.Warn("config file watcher failed", "err", err)
		}
		if policyScheduler != nil {
			g.Go(func() error {
				policyScheduler.Run(gCtx)
				return nil
			})
		}
	}

	g.Go(func() error {
		slog.Info("serving lanpilot", "addr", server.Addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	})
	g.Go(func() error {
		<-gCtx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	})

	err = g.Wait()
	st.Wait()
	return err
}
