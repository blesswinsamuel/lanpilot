package lanpilot

import (
	"bufio"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
)

// ConntrackEntry represents a single active connection read from /proc/net/nf_conntrack.
type ConntrackEntry struct {
	Protocol     string `json:"protocol"`
	State        string `json:"state"`
	SrcIP        string `json:"src_ip"`
	SrcPort      int    `json:"src_port"`
	DstIP        string `json:"dst_ip"`
	DstPort      int    `json:"dst_port"`
	BytesSent    uint64 `json:"bytes_sent"`
	BytesRecv    uint64 `json:"bytes_recv"`
	PacketsSent  uint64 `json:"packets_sent"`
	PacketsRecv  uint64 `json:"packets_recv"`
	TimeoutSec   int    `json:"timeout_sec"`
}

// ReadConntrack reads and parses active connections from path (default /proc/net/nf_conntrack).
func ReadConntrack(path, ipFilter, protoFilter string, limit int) ([]ConntrackEntry, error) {
	if path == "" {
		path = "/proc/net/nf_conntrack"
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseConntrack(f, ipFilter, protoFilter, limit)
}

func normalizeIPStr(raw string) string {
	s := strings.TrimSpace(raw)
	if ip := net.ParseIP(s); ip != nil {
		return ip.String()
	}
	return s
}

// ParseConntrack parses Linux /proc/net/nf_conntrack text lines.
func ParseConntrack(r io.Reader, ipFilter, protoFilter string, limit int) ([]ConntrackEntry, error) {
	ipFilter = normalizeIPStr(ipFilter)
	protoFilter = strings.ToUpper(strings.TrimSpace(protoFilter))
	if limit <= 0 {
		limit = 200
	} else if limit > 1000 {
		limit = 1000
	}

	var entries []ConntrackEntry
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 512*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}

		// Typical format:
		// ipv4 2 tcp 6 431999 ESTABLISHED src=10.100.10.10 dst=142.250.183.14 sport=52341 dport=443 packets=10 bytes=1200 src=142.250.183.14 dst=203.0.113.1 sport=443 dport=52341 packets=12 bytes=5400 [ASSURED] ...
		proto := strings.ToUpper(fields[2])
		if protoFilter != "" && proto != protoFilter {
			continue
		}
		timeout, _ := strconv.Atoi(fields[4])

		state := ""
		idx := 5
		if idx < len(fields) && !strings.Contains(fields[idx], "=") && !strings.HasPrefix(fields[idx], "[") {
			state = fields[idx]
			idx++
		}

		var e ConntrackEntry
		var replySrcIP, replyDstIP string
		e.Protocol = proto
		e.State = state
		e.TimeoutSec = timeout

		dir := 0 // 0 = original tuple, 1 = reply tuple
		seenSrc := 0
		for ; idx < len(fields); idx++ {
			tok := fields[idx]
			k, v, ok := strings.Cut(tok, "=")
			if !ok {
				continue
			}
			switch k {
			case "src":
				if seenSrc == 0 {
					e.SrcIP = normalizeIPStr(v)
					dir = 0
				} else {
					replySrcIP = normalizeIPStr(v)
					dir = 1
				}
				seenSrc++
			case "dst":
				if dir == 0 {
					e.DstIP = normalizeIPStr(v)
				} else {
					replyDstIP = normalizeIPStr(v)
				}
			case "sport":
				if dir == 0 {
					e.SrcPort, _ = strconv.Atoi(v)
				}
			case "dport":
				if dir == 0 {
					e.DstPort, _ = strconv.Atoi(v)
				}
			case "packets":
				p, _ := strconv.ParseUint(v, 10, 64)
				if dir == 0 {
					e.PacketsSent = p
				} else {
					e.PacketsRecv = p
				}
			case "bytes":
				b, _ := strconv.ParseUint(v, 10, 64)
				if dir == 0 {
					e.BytesSent = b
				} else {
					e.BytesRecv = b
				}
			}
		}

		if e.SrcIP == "" && e.DstIP == "" {
			continue
		}
		if ipFilter != "" &&
			e.SrcIP != ipFilter && e.DstIP != ipFilter &&
			replySrcIP != ipFilter && replyDstIP != ipFilter {
			continue
		}

		entries = append(entries, e)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	sort.Slice(entries, func(i, j int) bool {
		return (entries[i].BytesSent + entries[i].BytesRecv) > (entries[j].BytesSent + entries[j].BytesRecv)
	})
	if len(entries) > limit {
		entries = entries[:limit]
	}
	return entries, nil
}
