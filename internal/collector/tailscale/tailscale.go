package tailscale

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// TailscalePeer represents a read-only peer node from Tailscale LocalAPI / `tailscale status --json`.
type TailscalePeer struct {
	HostName       string   `json:"host_name"`
	DNSName        string   `json:"dns_name"`
	TailscaleIPs   []string `json:"tailscale_ips"`
	OS             string   `json:"os"`
	Online         bool     `json:"online"`
	Active         bool     `json:"active"`
	ExitNode       bool     `json:"exit_node"`
	ExitNodeOption bool     `json:"exit_node_option"`
	Relay          string   `json:"relay"`
	CurAddr        string   `json:"cur_addr"`
	RxBytes        uint64   `json:"rx_bytes"`
	TxBytes        uint64   `json:"tx_bytes"`
	LastSeenUnix   int64    `json:"last_seen_unix"`
}

// TailscaleStatus represents the current Tailscale daemon state.
type TailscaleStatus struct {
	Available    bool            `json:"available"`
	BackendState string          `json:"backend_state"`
	ErrorMessage string          `json:"error_message"`
	Self         *TailscalePeer  `json:"self,omitempty"`
	Peers        []TailscalePeer `json:"peers"`
}

type tsRawStatus struct {
	BackendState string                `json:"BackendState"`
	Self         *tsRawPeer            `json:"Self"`
	Peer         map[string]*tsRawPeer `json:"Peer"`
}

type tsRawPeer struct {
	HostName       string   `json:"HostName"`
	DNSName        string   `json:"DNSName"`
	TailscaleIPs   []string `json:"TailscaleIPs"`
	OS             string   `json:"OS"`
	Online         bool     `json:"Online"`
	Active         bool     `json:"Active"`
	ExitNode       bool     `json:"ExitNode"`
	ExitNodeOption bool     `json:"ExitNodeOption"`
	Relay          string   `json:"Relay"`
	CurAddr        string   `json:"CurAddr"`
	RxBytes        uint64   `json:"RxBytes"`
	TxBytes        uint64   `json:"TxBytes"`
	LastSeen       string   `json:"LastSeen"`
}

var (
	tsSocketPaths = []string{
		"/var/run/tailscale/tailscaled.sock",
		"/run/tailscale/tailscaled.sock",
	}

	tsCacheMu  sync.RWMutex
	tsCached   TailscaleStatus
	tsCacheExp time.Time
	tsSF       singleflight.Group

	tsHTTPClientMu sync.Mutex
	tsHTTPClients  = map[string]*http.Client{}
)

func convertTSPeer(p *tsRawPeer) TailscalePeer {
	if p == nil {
		return TailscalePeer{}
	}
	var lastSeen int64
	if p.LastSeen != "" && !strings.HasPrefix(p.LastSeen, "0001-01-01") {
		if t, err := time.Parse(time.RFC3339Nano, p.LastSeen); err == nil {
			lastSeen = t.Unix()
		}
	}
	return TailscalePeer{
		HostName:       p.HostName,
		DNSName:        strings.TrimSuffix(p.DNSName, "."),
		TailscaleIPs:   p.TailscaleIPs,
		OS:             p.OS,
		Online:         p.Online,
		Active:         p.Active,
		ExitNode:       p.ExitNode,
		ExitNodeOption: p.ExitNodeOption,
		Relay:          p.Relay,
		CurAddr:        p.CurAddr,
		RxBytes:        p.RxBytes,
		TxBytes:        p.TxBytes,
		LastSeenUnix:   lastSeen,
	}
}

func getTSHTTPClient(sockPath string) *http.Client {
	tsHTTPClientMu.Lock()
	defer tsHTTPClientMu.Unlock()
	if c, ok := tsHTTPClients[sockPath]; ok {
		return c
	}
	d := &net.Dialer{Timeout: time.Second}
	c := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return d.DialContext(ctx, "unix", sockPath)
			},
			MaxIdleConnsPerHost: 2,
		},
	}
	tsHTTPClients[sockPath] = c
	return c
}

func fetchTailscaleLocalAPI(ctx context.Context) ([]byte, error) {
	var lastErr error
	for _, sockPath := range tsSocketPaths {
		if _, err := os.Stat(sockPath); err != nil {
			lastErr = err
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://local-tailscaled.sock/localapi/v0/status", nil)
		if err != nil {
			lastErr = err
			continue
		}
		resp, err := getTSHTTPClient(sockPath).Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("localapi status %d", resp.StatusCode)
			continue
		}
		return body, nil
	}
	return nil, lastErr
}

func fetchTailscaleCLI(ctx context.Context) ([]byte, error) {
	tsBin, err := exec.LookPath("tailscale")
	if err != nil {
		return nil, fmt.Errorf("tailscale binary not found")
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, tsBin, "status", "--json")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := err.Error()
		if se := strings.TrimSpace(stderr.String()); se != "" {
			msg = fmt.Sprintf("%s: %s", msg, se)
		}
		return nil, fmt.Errorf("%s", msg)
	}
	return out, nil
}

func queryTailscaleStatusUncached(ctx context.Context) TailscaleStatus {
	out, err := fetchTailscaleLocalAPI(ctx)
	if err != nil {
		out, err = fetchTailscaleCLI(ctx)
		if err != nil {
			return TailscaleStatus{
				Available:    false,
				ErrorMessage: err.Error(),
			}
		}
	}

	var raw tsRawStatus
	if err := json.Unmarshal(out, &raw); err != nil {
		return TailscaleStatus{
			Available:    false,
			ErrorMessage: err.Error(),
		}
	}

	st := TailscaleStatus{
		Available:    true,
		BackendState: raw.BackendState,
	}
	if raw.Self != nil {
		self := convertTSPeer(raw.Self)
		st.Self = &self
	}
	for _, p := range raw.Peer {
		if p == nil {
			continue
		}
		st.Peers = append(st.Peers, convertTSPeer(p))
	}
	sort.Slice(st.Peers, func(i, j int) bool {
		if st.Peers[i].Online != st.Peers[j].Online {
			return st.Peers[i].Online
		}
		a := strings.ToLower(st.Peers[i].HostName)
		b := strings.ToLower(st.Peers[j].HostName)
		if a != b {
			return a < b
		}
		return st.Peers[i].DNSName < st.Peers[j].DNSName
	})
	return st
}

// GetTailscaleStatus queries tailscaled via LocalAPI Unix socket (falling back to CLI),
// cached for 5s on success (2s on failure) and deduplicated via singleflight.
func GetTailscaleStatus(ctx context.Context) TailscaleStatus {
	now := time.Now()
	tsCacheMu.RLock()
	if now.Before(tsCacheExp) {
		st := tsCached
		tsCacheMu.RUnlock()
		return st
	}
	tsCacheMu.RUnlock()

	res, _, _ := tsSF.Do("status", func() (any, error) {
		now := time.Now()
		tsCacheMu.RLock()
		if now.Before(tsCacheExp) {
			st := tsCached
			tsCacheMu.RUnlock()
			return st, nil
		}
		tsCacheMu.RUnlock()

		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		st := queryTailscaleStatusUncached(fetchCtx)

		ttl := 5 * time.Second
		if !st.Available {
			ttl = 2 * time.Second
		}
		tsCacheMu.Lock()
		tsCached = st
		tsCacheExp = time.Now().Add(ttl)
		tsCacheMu.Unlock()
		return st, nil
	})
	return res.(TailscaleStatus)
}
