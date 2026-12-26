package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/blesswinsamuel/lanpilot/internal/events"
)

// WebhookConfig configures the optional event webhook notifier.
type WebhookConfig struct {
	URL    string
	Format string // "auto", "ntfy", "discord", "json"
	Client *http.Client
}

// Notifier subscribes to an events.Bus and delivers alerts to a webhook endpoint.
type Notifier struct {
	url    string
	format string
	client *http.Client
}

// New creates a Notifier. If url is empty, returns nil.
func New(cfg WebhookConfig) *Notifier {
	u := strings.TrimSpace(cfg.URL)
	if u == "" {
		return nil
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	format := strings.ToLower(strings.TrimSpace(cfg.Format))
	if format == "" || format == "auto" {
		switch {
		case strings.Contains(u, "discord.com/api/webhooks") || strings.Contains(u, "discordapp.com/api/webhooks"):
			format = "discord"
		case strings.Contains(u, "ntfy.sh") || strings.Contains(u, "/ntfy/"):
			format = "ntfy"
		default:
			format = "json"
		}
	}
	return &Notifier{
		url:    u,
		format: format,
		client: client,
	}
}

// Enabled reports whether notifications are active.
func (n *Notifier) Enabled() bool {
	return n != nil && n.url != ""
}

// Format returns the active payload format.
func (n *Notifier) Format() string {
	if n == nil {
		return ""
	}
	return n.format
}

// Run consumes events from bus until ctx is cancelled.
func (n *Notifier) Run(ctx context.Context, bus *events.Bus) {
	if !n.Enabled() || bus == nil {
		return
	}
	ch, unsub := bus.Subscribe(64)
	defer unsub()

	slog.Info("webhook notifier started", "format", n.format)
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if !shouldNotify(ev) {
				continue
			}
			if err := n.Send(ctx, ev); err != nil {
				slog.Warn("webhook delivery failed", "kind", ev.Kind, "err", err)
			}
		}
	}
}

func shouldNotify(ev events.Event) bool {
	switch ev.Kind {
	case events.KindDeviceJoined, events.KindWanTransition, events.KindPolicyReload, events.KindSystemAlert:
		return true
	case events.KindDDNSUpdate:
		return ev.Severity == events.SeverityError || ev.Severity == events.SeverityWarn
	default:
		return ev.Severity == events.SeverityError
	}
}

// Send posts a single event to the configured webhook endpoint.
func (n *Notifier) Send(ctx context.Context, ev events.Event) error {
	var body []byte
	var contentType string
	var err error

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	switch n.format {
	case "ntfy":
		body = []byte(ev.Message)
		contentType = "text/plain; charset=utf-8"
	case "discord":
		payload := map[string]string{
			"content": fmt.Sprintf("**[%s] %s**\n%s", strings.ToUpper(string(ev.Severity)), ev.Title, ev.Message),
		}
		body, err = json.Marshal(payload)
		contentType = "application/json"
	default:
		body, err = json.Marshal(ev)
		contentType = "application/json"
	}
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, n.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", "lanpilot-notifier/1.0")
	if n.format == "ntfy" {
		req.Header.Set("Title", ev.Title)
		switch ev.Severity {
		case events.SeverityError:
			req.Header.Set("Priority", "high")
			req.Header.Set("Tags", "rotating_light")
		case events.SeverityWarn:
			req.Header.Set("Priority", "default")
			req.Header.Set("Tags", "warning")
		default:
			req.Header.Set("Priority", "low")
			req.Header.Set("Tags", "information_source")
		}
	}

	resp, err := n.client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}
