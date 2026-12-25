package main

import (
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1/lanpilotv1connect"
	"github.com/blesswinsamuel/lanpilot/internal/api"
	"github.com/blesswinsamuel/lanpilot/internal/lanpilot"
	"github.com/blesswinsamuel/lanpilot/internal/lanpilot/ddns"
	"github.com/blesswinsamuel/lanpilot/internal/networkmgr"
	"github.com/blesswinsamuel/lanpilot/internal/tsdb"
	"github.com/blesswinsamuel/lanpilot/internal/web"
	"github.com/rs/cors"
)

const (
	defaultLANSubnetCIDR = "10.100.0.0/16"
	rpcGzipMinBytes      = 1024
)

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		name, params, hasParams := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		if hasParams {
			for _, p := range strings.Split(params, ";") {
				k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
				if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
					if q, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && q <= 0 {
						return false
					}
				}
			}
		}
		return true
	}
	return false
}

func appendVaryHeader(h http.Header, value string) {
	for _, existing := range h.Values("Vary") {
		for _, tok := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), value) {
				return
			}
		}
	}
	h.Add("Vary", value)
}

type gzipResponseWriter struct {
	http.ResponseWriter
	statusCode  int
	wroteHeader bool
	decided     bool
	compressing bool
	buf         []byte
	gzw         *gzip.Writer
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.decided {
		g.ResponseWriter.WriteHeader(code)
		return
	}
	g.statusCode = code
	g.wroteHeader = true
}

func (g *gzipResponseWriter) shouldSkipCompression() bool {
	if g.statusCode == http.StatusNoContent || g.statusCode == http.StatusNotModified {
		return true
	}
	return g.ResponseWriter.Header().Get("Content-Encoding") != ""
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.wroteHeader {
		g.statusCode = http.StatusOK
		g.wroteHeader = true
	}
	if g.decided {
		if g.compressing {
			return g.gzw.Write(p)
		}
		return g.ResponseWriter.Write(p)
	}
	if g.shouldSkipCompression() {
		g.decided = true
		g.ResponseWriter.WriteHeader(g.statusCode)
		return g.ResponseWriter.Write(p)
	}
	g.buf = append(g.buf, p...)
	if len(g.buf) < rpcGzipMinBytes {
		return len(p), nil
	}
	g.startGzip()
	if _, err := g.gzw.Write(g.buf); err != nil {
		return 0, err
	}
	g.buf = nil
	return len(p), nil
}

func (g *gzipResponseWriter) startGzip() {
	g.decided = true
	g.compressing = true
	h := g.ResponseWriter.Header()
	if h.Get("Content-Type") == "" && len(g.buf) > 0 {
		h.Set("Content-Type", http.DetectContentType(g.buf))
	}
	h.Set("Content-Encoding", "gzip")
	h.Del("Content-Length")
	appendVaryHeader(h, "Accept-Encoding")
	g.ResponseWriter.WriteHeader(g.statusCode)

	gzw := gzipWriterPool.Get().(*gzip.Writer)
	gzw.Reset(g.ResponseWriter)
	g.gzw = gzw
}

func (g *gzipResponseWriter) Flush() {
	if g.compressing && g.gzw != nil {
		_ = g.gzw.Flush()
	} else if !g.decided && g.wroteHeader {
		g.decided = true
		g.ResponseWriter.WriteHeader(g.statusCode)
		if len(g.buf) > 0 {
			_, _ = g.ResponseWriter.Write(g.buf)
			g.buf = nil
		}
	}
	if fl, ok := g.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (g *gzipResponseWriter) finish() {
	if g.compressing && g.gzw != nil {
		_ = g.gzw.Close()
		g.gzw.Reset(io.Discard)
		gzipWriterPool.Put(g.gzw)
		g.gzw = nil
		return
	}
	if !g.decided && g.wroteHeader {
		if len(g.buf) > 0 {
			appendVaryHeader(g.ResponseWriter.Header(), "Accept-Encoding")
		}
		g.ResponseWriter.WriteHeader(g.statusCode)
		if len(g.buf) > 0 {
			_, _ = g.ResponseWriter.Write(g.buf)
			g.buf = nil
		}
	}
}

// gzipMiddleware compresses unary RPC responses >= rpcGzipMinBytes when the client accepts gzip,
// while bypassing ServerStream endpoints such as StreamLiveStats.
func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == lanpilotv1connect.LanpilotServiceStreamLiveStatsProcedure ||
			!acceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w, statusCode: http.StatusOK}
		defer gw.finish()
		next.ServeHTTP(gw, r)
	})
}

func parseLANSubnet(raw string) (uint32, uint32, error) {
	cidr := strings.TrimSpace(raw)
	if cidr == "" {
		cidr = defaultLANSubnetCIDR
	}

	_, subnet, err := net.ParseCIDR(cidr)
	if err != nil {
		return 0, 0, fmt.Errorf("parse CIDR %q: %w", cidr, err)
	}

	ip := subnet.IP.To4()
	if ip == nil {
		return 0, 0, fmt.Errorf("LAN_SUBNET_CIDR must be IPv4, got %q", cidr)
	}
	if len(subnet.Mask) != net.IPv4len {
		return 0, 0, fmt.Errorf("unexpected subnet mask size for %q", cidr)
	}

	lanSubnetIP := binary.LittleEndian.Uint32(ip)
	lanSubnetMask := binary.LittleEndian.Uint32(subnet.Mask)
	return lanSubnetIP, lanSubnetMask, nil
}

func parseDurationWithDefault(raw string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return fallback, nil
	}

	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, err
	}
	if duration <= 0 {
		return 0, fmt.Errorf("duration must be positive, got %v", duration)
	}
	return duration, nil
}

func envOrFile(envName, fileEnvName string) (string, error) {
	if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
		return v, nil
	}
	path := strings.TrimSpace(os.Getenv(fileEnvName))
	if path == "" {
		return "", nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s %q: %w", fileEnvName, path, err)
	}
	return strings.TrimSpace(string(data)), nil
}

func parseBoolWithDefault(raw string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(raw))
	if v == "" {
		return fallback
	}
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func parseDomains(raw string) []string {
	parts := strings.Split(raw, ",")
	var domains []string
	for _, p := range parts {
		d := strings.TrimSpace(p)
		if d != "" {
			domains = append(domains, d)
		}
	}
	return domains
}

func setupDDNS(ctx context.Context, tsdbDB *tsdb.DB) *ddns.Manager {
	providerName := strings.ToLower(strings.TrimSpace(os.Getenv("DDNS_PROVIDER")))
	domains := parseDomains(os.Getenv("DDNS_DOMAINS"))

	enabledRaw := os.Getenv("DDNS_ENABLED")
	enabled := false
	if enabledRaw != "" {
		enabled = parseBoolWithDefault(enabledRaw, false)
	} else if providerName != "" && len(domains) > 0 {
		enabled = true
	}

	checkInterval, err := parseDurationWithDefault(os.Getenv("DDNS_CHECK_INTERVAL"), 5*time.Minute)
	if err != nil {
		log.Printf("warn: invalid DDNS_CHECK_INTERVAL: %v, defaulting to 5m", err)
		checkInterval = 5 * time.Minute
	}

	checkIPv4 := parseBoolWithDefault(os.Getenv("DDNS_IPV4"), true)
	checkIPv6 := parseBoolWithDefault(os.Getenv("DDNS_IPV6"), false)

	detector := ddns.NewDetector(ddns.DetectorConfig{
		Source: os.Getenv("DDNS_IP_SOURCE"),
	})

	var provider ddns.Provider
	switch providerName {
	case "cloudflare":
		token, err := envOrFile("CLOUDFLARE_API_TOKEN", "CLOUDFLARE_API_TOKEN_FILE")
		if err != nil {
			log.Printf("warn: %v", err)
			break
		}
		zoneID := os.Getenv("CLOUDFLARE_ZONE_ID")
		proxied := parseBoolWithDefault(os.Getenv("CLOUDFLARE_PROXIED"), false)
		cfProvider, err := ddns.NewCloudflareProvider(ddns.CloudflareConfig{
			APIToken: token,
			ZoneID:   zoneID,
			Proxied:  proxied,
		})
		if err != nil {
			log.Printf("warn: failed to initialize Cloudflare DDNS provider: %v", err)
		} else {
			provider = cfProvider
		}
	case "duckdns":
		token, err := envOrFile("DUCKDNS_TOKEN", "DUCKDNS_TOKEN_FILE")
		if err != nil {
			log.Printf("warn: %v", err)
			break
		}
		duckProvider, err := ddns.NewDuckDNSProvider(ddns.DuckDNSConfig{
			Token: token,
		})
		if err != nil {
			log.Printf("warn: failed to initialize DuckDNS provider: %v", err)
		} else {
			provider = duckProvider
		}
	case "generic_http", "generic":
		updateURL := os.Getenv("DDNS_UPDATE_URL")
		genProvider, err := ddns.NewGenericProvider(ddns.GenericConfig{
			URLTemplate: updateURL,
			HTTPMethod:  os.Getenv("DDNS_HTTP_METHOD"),
		})
		if err != nil {
			log.Printf("warn: failed to initialize Generic HTTP DDNS provider: %v", err)
		} else {
			provider = genProvider
		}
	default:
		if providerName != "" {
			log.Printf("warn: unknown DDNS provider: %q", providerName)
		}
	}

	mgr := ddns.NewManager(ddns.ManagerConfig{
		Enabled:   enabled && provider != nil,
		Provider:  provider,
		Detector:  detector,
		Domains:   domains,
		Interval:  checkInterval,
		CheckIPv4: checkIPv4,
		CheckIPv6: checkIPv6,
		Store:     tsdbDB,
	})

	if enabled && provider != nil {
		go mgr.Start(ctx)
	}

	return mgr
}

func main() {
	if len(os.Args) < 2 {
		log.Fatalf("Please specify a network interface")
	}

	// Look up the network interface by name.
	ifaceName := os.Args[1]
	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		log.Fatalf("lookup network iface %q: %s", ifaceName, err)
	}

	checkTargets, err := lanpilot.ParseTargetConfigs(os.Getenv("INTERNET_CHECK_TARGETS"))
	if err != nil {
		log.Fatalf("invalid INTERNET_CHECK_TARGETS: %v", err)
	}

	checkInterval, err := parseDurationWithDefault(os.Getenv("INTERNET_CHECK_INTERVAL"), 15*time.Second)
	if err != nil {
		log.Fatalf("invalid INTERNET_CHECK_INTERVAL: %v", err)
	}

	lanSubnetCIDR := strings.TrimSpace(os.Getenv("LAN_SUBNET_CIDR"))
	if lanSubnetCIDR == "" {
		lanSubnetCIDR = defaultLANSubnetCIDR
	}
	lanSubnetIP, lanSubnetMask, err := parseLANSubnet(lanSubnetCIDR)
	if err != nil {
		log.Fatalf("invalid LAN_SUBNET_CIDR: %v", err)
	}

	ebpfCollector := lanpilot.NewEbpfCollector()
	ebpfCollector.SetLANSubnet(lanSubnetIP, lanSubnetMask)
	if err := ebpfCollector.Load(); err != nil {
		log.Fatalf("could not load ebpf collector: %s", err)
	}
	defer ebpfCollector.Close()
	if err := ebpfCollector.Attach(iface); err != nil {
		log.Fatalf("could not attach ebpf collector to iface %q: %s", iface.Name, err)
	}

	log.Printf("Attached eBPF collector to iface %q (index %d)", iface.Name, iface.Index)
	log.Printf("Press Ctrl-C to exit and remove the program")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Initialize SQLite TSDB
	dbPath := strings.TrimSpace(os.Getenv("DB_PATH"))
	if dbPath == "" {
		dbPath = "/var/lib/lanpilot/lanpilot.db"
	}
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0750); err != nil {
			log.Fatalf("failed to create DB directory %s: %v", filepath.Dir(dbPath), err)
		}
	}
	tsdbDB, err := tsdb.Open(dbPath)
	if err != nil {
		log.Fatalf("failed to open TSDB at %s: %v", dbPath, err)
	}
	defer tsdbDB.Close()
	tsdbDB.StartRetentionWorker(ctx, 1*time.Hour, 7*24*time.Hour)

	arpCollector := lanpilot.NewArpCollector("/proc/net/arp")
	arpCollector.SetCacheTTL(2 * time.Second)
	internetChecker := lanpilot.NewInternetChecker(checkInterval, checkTargets, tsdbDB)
	internetChecker.SetSampleSink(func(samples []lanpilot.MetricSample) {
		dbSamples := make([]tsdb.Sample, len(samples))
		for i, s := range samples {
			dbSamples[i] = tsdb.Sample{
				Metric:    s.Metric,
				Labels:    s.Labels,
				Timestamp: s.Timestamp,
				Value:     s.Value,
			}
		}
		if err := tsdbDB.InsertSamples(dbSamples); err != nil {
			log.Printf("warn: failed to insert internet check samples: %v", err)
		}
	})

	go internetChecker.Start(ctx)

	sampleInterval, err := parseDurationWithDefault(os.Getenv("SAMPLE_INTERVAL"), 15*time.Second)
	if err != nil {
		log.Fatalf("invalid SAMPLE_INTERVAL: %v", err)
	}

	sampler := tsdb.NewSampler(tsdbDB, ebpfCollector, arpCollector, internetChecker, sampleInterval)
	sampler.Start(ctx)

	dhcpReader := lanpilot.NewDHCPLeaseReader(os.Getenv("DHCP_LEASES_FILE"))
	ddnsManager := setupDDNS(ctx, tsdbDB)

	networkMgr, err := networkmgr.NewManager(networkmgr.Options{
		DevicesPath:          os.Getenv("DEVICES_CONFIG_PATH"),
		DnsmasqDhcpHostsPath: os.Getenv("DNSMASQ_DHCP_HOSTS_PATH"),
		DnsmasqHostsPath:     os.Getenv("DNSMASQ_HOSTS_PATH"),
		DnsmasqAddressesPath: os.Getenv("DNSMASQ_ADDRESSES_PATH"),
		NftablesSetsPath:     os.Getenv("NFTABLES_SETS_PATH"),
		NftablesTable:        os.Getenv("NFTABLES_TABLE"),
	})
	if err != nil {
		log.Printf("warn: failed to initialize network manager: %v", err)
	}

	routerService := api.NewLanpilotService(
		iface.Name,
		lanSubnetCIDR,
		ebpfCollector,
		arpCollector,
		internetChecker,
		tsdbDB,
		sampler,
		dhcpReader,
		ddnsManager,
		networkMgr,
	)
	routerService.SetDBPath(dbPath)

	sessionSecret, err := envOrFile("AUTH_SESSION_SECRET", "AUTH_SESSION_SECRET_FILE")
	if err != nil {
		log.Fatalf("invalid auth session secret: %v", err)
	}
	authMgr, err := api.NewAuthManager(
		os.Getenv("AUTH_PASSWORD"),
		os.Getenv("AUTH_PASSWORD_FILE"),
		[]byte(sessionSecret),
	)
	if err != nil {
		log.Fatalf("invalid auth configuration: %v", err)
	}
	if apiToken, err := envOrFile("AUTH_API_TOKEN", "AUTH_API_TOKEN_FILE"); err != nil {
		log.Fatalf("invalid AUTH_API_TOKEN: %v", err)
	} else if apiToken != "" {
		authMgr.SetAPIToken(apiToken)
	}
	if authMgr.Enabled() {
		log.Printf("Password authentication enabled")
	} else {
		log.Printf("warn: AUTH_PASSWORD / AUTH_PASSWORD_FILE not set; running without authentication")
	}
	routerService.SetAuthManager(authMgr)

	// Register overrides provider BEFORE starting the config watcher so early reloads never drop overrides.
	if networkMgr != nil {
		networkMgr.SetOverridesProvider(func(devices []networkmgr.Device) []networkmgr.TagOverride {
			return routerService.ComputeRuntimeTagOverridesForDevices(time.Now(), devices)
		})
		if err := networkMgr.ApplyRuntimeChanges(); err != nil {
			log.Printf("warn: initial runtime policy apply failed: %v", err)
		}
		if err := networkMgr.StartWatcher(ctx); err != nil {
			log.Printf("warn: failed to start config file watcher: %v", err)
		}
	}
	go routerService.StartPolicyLoop(ctx)

	rpcPath, rpcHandler := lanpilotv1connect.NewLanpilotServiceHandler(
		routerService,
		connect.WithCompressMinBytes(rpcGzipMinBytes),
	)
	protectedRPCHandler := gzipMiddleware(authMgr.WrapHTTP(rpcHandler))

	port := os.Getenv("PORT")
	if port == "" {
		port = "9156"
	}
	host := os.Getenv("HOST")
	if host == "" {
		host = "0.0.0.0"
	}

	var allowedOrigins []string
	for _, o := range strings.Split(os.Getenv("CORS_ALLOWED_ORIGINS"), ",") {
		o = strings.TrimSpace(o)
		if o != "" {
			allowedOrigins = append(allowedOrigins, o)
		}
	}

	corsHandler := cors.New(cors.Options{
		AllowedOrigins:   allowedOrigins,
		AllowCredentials: len(allowedOrigins) > 0,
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
	mux.Handle(rpcPath, protectedRPCHandler)
	mux.Handle("/", web.Handler())

	server := &http.Server{
		Addr:              net.JoinHostPort(host, port),
		Handler:           corsHandler.Handler(mux),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	serverErrCh := make(chan error, 1)
	go func() {
		log.Printf("Serving lanpilot on %s", server.Addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		log.Print("Received signal, shutting down")
	case err := <-serverErrCh:
		log.Printf("server failed: %v", err)
		stop()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown failed: %v", err)
	}
	sampler.Wait()
	tsdbDB.Wait()
}
