package lanpilot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// TailscalePeer represents a read-only peer node from `tailscale status --json`.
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
	BackendState string                 `json:"BackendState"`
	Self         *tsRawPeer             `json:"Self"`
	Peer         map[string]*tsRawPeer  `json:"Peer"`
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

// GetTailscaleStatus executes `tailscale status --json` and returns a simplified read-only status.
func GetTailscaleStatus(ctx context.Context) TailscaleStatus {
	tsBin, err := exec.LookPath("tailscale")
	if err != nil {
		return TailscaleStatus{
			Available:    false,
			ErrorMessage: "tailscale binary not found",
		}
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
		return TailscaleStatus{
			Available:    false,
			ErrorMessage: msg,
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
