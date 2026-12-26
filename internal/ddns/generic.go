package ddns

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type GenericConfig struct {
	URLTemplate string // e.g. "https://user:pass@dyn.example.com/nic/update?hostname={domain}&myip={ipv4}"
	HTTPMethod  string // GET (default) or POST
	HTTPClient  *http.Client
}

type GenericProvider struct {
	cfg        GenericConfig
	httpClient *http.Client
}

func NewGenericProvider(cfg GenericConfig) (*GenericProvider, error) {
	tmpl := strings.TrimSpace(cfg.URLTemplate)
	if tmpl == "" {
		return nil, fmt.Errorf("generic DDNS URL template is required")
	}
	parsed, err := url.Parse(tmpl)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("generic DDNS URL template must use http or https scheme")
	}
	cfg.URLTemplate = tmpl
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	method := strings.ToUpper(strings.TrimSpace(cfg.HTTPMethod))
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodPost && method != http.MethodPut {
		return nil, fmt.Errorf("unsupported generic DDNS HTTP method %q (must be GET, POST, or PUT)", method)
	}
	cfg.HTTPMethod = method

	return &GenericProvider{
		cfg:        cfg,
		httpClient: client,
	}, nil
}

func (p *GenericProvider) Name() string {
	return "generic_http"
}

func (p *GenericProvider) Update(ctx context.Context, req UpdateRequest) (*UpdateResult, error) {
	if len(req.Domains) == 0 {
		return nil, fmt.Errorf("no domains specified")
	}

	totalUpdated := 0
	for _, domain := range req.Domains {
		domain = strings.TrimSpace(domain)
		if domain == "" {
			continue
		}
		if err := p.updateDomain(ctx, domain, req.IPv4, req.IPv6); err != nil {
			return nil, err
		}
		totalUpdated++
	}
	if totalUpdated == 0 {
		return nil, fmt.Errorf("no valid domains specified")
	}

	return &UpdateResult{
		UpdatedRecords: totalUpdated,
		Message:        fmt.Sprintf("Generic HTTP update succeeded for %d domains", totalUpdated),
		Success:        true,
	}, nil
}

func (p *GenericProvider) updateDomain(ctx context.Context, domain, ipv4, ipv6 string) error {
	u := p.cfg.URLTemplate
	u = strings.ReplaceAll(u, "{domain}", url.QueryEscape(domain))
	u = strings.ReplaceAll(u, "{ipv4}", url.QueryEscape(ipv4))
	u = strings.ReplaceAll(u, "{ipv6}", url.QueryEscape(ipv6))
	ip := ipv4
	if ip == "" {
		ip = ipv6
	}
	u = strings.ReplaceAll(u, "{ip}", url.QueryEscape(ip))

	httpReq, err := http.NewRequestWithContext(ctx, p.cfg.HTTPMethod, u, nil)
	if err != nil {
		return fmt.Errorf("create request for %s: %w", domain, sanitizeURLError(err))
	}
	httpReq.Header.Set("User-Agent", "lanpilot-ddns/1.0")

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("http request failed for %s: %w", domain, sanitizeURLError(err))
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := readBodyLimited(resp.Body, 512)
		return fmt.Errorf("request for %s failed with status %d: %s", domain, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}
