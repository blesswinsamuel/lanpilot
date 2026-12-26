package config

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"strings"
	"time"
)

const (
	DefaultLANSubnetCIDR = "10.100.0.0/16"
	DefaultDBPath        = "/var/lib/lanpilot/lanpilot.db"
	DefaultDevicesPath   = "/var/lib/lanpilot/devices.yaml"
	DefaultNftablesTable = "ip filter"
	DefaultHost          = "0.0.0.0"
	DefaultPort          = "9156"
)

// Config holds all runtime configuration for the lanpilot daemon, loaded once at startup.
type Config struct {
	InterfaceName string

	Host           string
	Port           string
	AllowedOrigins []string

	LANSubnetCIDR string
	LANSubnetIP   uint32
	LANSubnetMask uint32

	DBPath        string
	Retention     time.Duration
	RawRetention  time.Duration
	SampleInterval time.Duration

	CheckTargets  string
	CheckInterval time.Duration

	DHCPLeasesFile string

	DevicesConfigPath    string
	DnsmasqDhcpHostsPath string
	DnsmasqHostsPath     string
	DnsmasqAddressesPath string
	NftablesSetsPath     string
	NftablesTable        string

	AuthPassword      string
	AuthSessionSecret []byte
	AuthAPIToken      string

	DDNS DDNSConfig

	NotifyWebhookURL string
	NotifyFormat     string // "auto", "ntfy", "discord", "json"
}

// DDNSConfig holds Dynamic DNS configuration.
type DDNSConfig struct {
	Enabled       bool
	Provider      string
	Domains       []string
	CheckInterval time.Duration
	CheckIPv4     bool
	CheckIPv6     bool
	IPSource      string

	CloudflareAPIToken string
	CloudflareZoneID   string
	CloudflareProxied  bool

	DuckDNSToken string

	GenericURLTemplate string
	GenericHTTPMethod  string
}

// Load parses configuration from CLI arguments and environment variables.
func Load(args []string) (Config, error) {
	if len(args) < 1 || strings.TrimSpace(args[0]) == "" {
		return Config{}, fmt.Errorf("usage: lanpilot <network-interface>")
	}
	ifaceName := strings.TrimSpace(args[0])

	lanCIDR := envDefault("LAN_SUBNET_CIDR", DefaultLANSubnetCIDR)
	lanIP, lanMask, err := ParseLANSubnet(lanCIDR)
	if err != nil {
		return Config{}, fmt.Errorf("invalid LAN_SUBNET_CIDR: %w", err)
	}

	sampleInterval, err := parseDuration("SAMPLE_INTERVAL", 15*time.Second)
	if err != nil {
		return Config{}, err
	}
	checkInterval, err := parseDuration("INTERNET_CHECK_INTERVAL", 15*time.Second)
	if err != nil {
		return Config{}, err
	}
	retention, err := parseDuration("RETENTION", 7*24*time.Hour)
	if err != nil {
		return Config{}, err
	}
	rawRetention, err := parseDuration("RAW_RETENTION", 24*time.Hour)
	if err != nil {
		return Config{}, err
	}

	authPassword, err := envOrFile("AUTH_PASSWORD", "AUTH_PASSWORD_FILE")
	if err != nil {
		return Config{}, err
	}
	authSecret, err := envOrFile("AUTH_SESSION_SECRET", "AUTH_SESSION_SECRET_FILE")
	if err != nil {
		return Config{}, err
	}
	authAPIToken, err := envOrFile("AUTH_API_TOKEN", "AUTH_API_TOKEN_FILE")
	if err != nil {
		return Config{}, err
	}

	ddnsCfg, err := loadDDNSConfig()
	if err != nil {
		return Config{}, err
	}

	notifyURL, err := envOrFile("NOTIFY_WEBHOOK_URL", "NOTIFY_WEBHOOK_URL_FILE")
	if err != nil {
		return Config{}, err
	}

	return Config{
		InterfaceName:        ifaceName,
		Host:                 envDefault("HOST", DefaultHost),
		Port:                 envDefault("PORT", DefaultPort),
		AllowedOrigins:       parseCSV(os.Getenv("CORS_ALLOWED_ORIGINS")),
		LANSubnetCIDR:        lanCIDR,
		LANSubnetIP:          lanIP,
		LANSubnetMask:        lanMask,
		DBPath:               envDefault("DB_PATH", DefaultDBPath),
		Retention:            retention,
		RawRetention:         rawRetention,
		SampleInterval:       sampleInterval,
		CheckTargets:         os.Getenv("INTERNET_CHECK_TARGETS"),
		CheckInterval:        checkInterval,
		DHCPLeasesFile:       strings.TrimSpace(os.Getenv("DHCP_LEASES_FILE")),
		DevicesConfigPath:    envDefault("DEVICES_CONFIG_PATH", DefaultDevicesPath),
		DnsmasqDhcpHostsPath: strings.TrimSpace(os.Getenv("DNSMASQ_DHCP_HOSTS_PATH")),
		DnsmasqHostsPath:     strings.TrimSpace(os.Getenv("DNSMASQ_HOSTS_PATH")),
		DnsmasqAddressesPath: strings.TrimSpace(os.Getenv("DNSMASQ_ADDRESSES_PATH")),
		NftablesSetsPath:     strings.TrimSpace(os.Getenv("NFTABLES_SETS_PATH")),
		NftablesTable:        envDefault("NFTABLES_TABLE", DefaultNftablesTable),
		AuthPassword:         authPassword,
		AuthSessionSecret:    []byte(authSecret),
		AuthAPIToken:         authAPIToken,
		DDNS:                 ddnsCfg,
		NotifyWebhookURL:     notifyURL,
		NotifyFormat:         strings.ToLower(envDefault("NOTIFY_FORMAT", "auto")),
	}, nil
}

func loadDDNSConfig() (DDNSConfig, error) {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("DDNS_PROVIDER")))
	domains := parseCSV(os.Getenv("DDNS_DOMAINS"))

	enabledRaw := strings.TrimSpace(os.Getenv("DDNS_ENABLED"))
	enabled := false
	if enabledRaw != "" {
		enabled = parseBool(enabledRaw, false)
	} else if provider != "" && len(domains) > 0 {
		enabled = true
	}

	interval, err := parseDuration("DDNS_CHECK_INTERVAL", 5*time.Minute)
	if err != nil {
		return DDNSConfig{}, err
	}

	cfToken, err := envOrFile("CLOUDFLARE_API_TOKEN", "CLOUDFLARE_API_TOKEN_FILE")
	if err != nil {
		return DDNSConfig{}, err
	}
	duckToken, err := envOrFile("DUCKDNS_TOKEN", "DUCKDNS_TOKEN_FILE")
	if err != nil {
		return DDNSConfig{}, err
	}

	return DDNSConfig{
		Enabled:            enabled,
		Provider:           provider,
		Domains:            domains,
		CheckInterval:      interval,
		CheckIPv4:          parseBool(os.Getenv("DDNS_IPV4"), true),
		CheckIPv6:          parseBool(os.Getenv("DDNS_IPV6"), false),
		IPSource:           strings.TrimSpace(os.Getenv("DDNS_IP_SOURCE")),
		CloudflareAPIToken: cfToken,
		CloudflareZoneID:   strings.TrimSpace(os.Getenv("CLOUDFLARE_ZONE_ID")),
		CloudflareProxied:  parseBool(os.Getenv("CLOUDFLARE_PROXIED"), false),
		DuckDNSToken:       duckToken,
		GenericURLTemplate: strings.TrimSpace(os.Getenv("DDNS_UPDATE_URL")),
		GenericHTTPMethod:  strings.TrimSpace(os.Getenv("DDNS_HTTP_METHOD")),
	}, nil
}

// ParseLANSubnet parses an IPv4 CIDR into little-endian uint32 network IP and mask for eBPF.
func ParseLANSubnet(raw string) (uint32, uint32, error) {
	cidr := strings.TrimSpace(raw)
	if cidr == "" {
		cidr = DefaultLANSubnetCIDR
	}
	_, subnet, err := net.ParseCIDR(cidr)
	if err != nil {
		return 0, 0, fmt.Errorf("parse CIDR %q: %w", cidr, err)
	}
	ip := subnet.IP.To4()
	if ip == nil {
		return 0, 0, fmt.Errorf("must be IPv4 CIDR, got %q", cidr)
	}
	if len(subnet.Mask) != net.IPv4len {
		return 0, 0, fmt.Errorf("unexpected subnet mask size for %q", cidr)
	}
	return binary.LittleEndian.Uint32(ip), binary.LittleEndian.Uint32(subnet.Mask), nil
}

func envDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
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
	val := strings.TrimSpace(string(data))
	if val == "" {
		return "", fmt.Errorf("%s %q is empty", fileEnvName, path)
	}
	return val, nil
}

func parseDuration(envName string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(envName))
	if raw == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: %w", envName, raw, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("invalid %s %q: duration must be positive", envName, raw)
	}
	return d, nil
}

func parseBool(raw string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(raw))
	if v == "" {
		return fallback
	}
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func parseCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}
