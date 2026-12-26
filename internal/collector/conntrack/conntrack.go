package conntrack

import (
	"bufio"
	"bytes"
	"container/heap"
	"io"
	"net"
	"os"
	"sort"
	"strings"
)

// ConntrackEntry represents a single active connection read from /proc/net/nf_conntrack.
type ConntrackEntry struct {
	Protocol    string `json:"protocol"`
	State       string `json:"state"`
	SrcIP       string `json:"src_ip"`
	SrcPort     int    `json:"src_port"`
	DstIP       string `json:"dst_ip"`
	DstPort     int    `json:"dst_port"`
	BytesSent   uint64 `json:"bytes_sent"`
	BytesRecv   uint64 `json:"bytes_recv"`
	PacketsSent uint64 `json:"packets_sent"`
	PacketsRecv uint64 `json:"packets_recv"`
	TimeoutSec  int    `json:"timeout_sec"`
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

func nextToken(b []byte) (tok, rest []byte) {
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t') {
		i++
	}
	if i == len(b) {
		return nil, nil
	}
	j := i
	for j < len(b) && b[j] != ' ' && b[j] != '\t' {
		j++
	}
	return b[i:j], b[j:]
}

func trimASCII(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\t' || b[0] == '\r') {
		b = b[1:]
	}
	for len(b) > 0 && (b[len(b)-1] == ' ' || b[len(b)-1] == '\t' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

func parseUintBytes(b []byte) uint64 {
	var n uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + uint64(c-'0')
	}
	return n
}

func equalFoldASCII(a []byte, upper string) bool {
	if len(a) != len(upper) {
		return false
	}
	for i := range len(a) {
		c := a[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c != upper[i] {
			return false
		}
	}
	return true
}

func matchIPBytes(raw []byte, filter string, filterBytes []byte, filterIsIPv6 bool) bool {
	if !filterIsIPv6 && bytes.IndexByte(raw, ':') < 0 {
		return bytes.Equal(raw, filterBytes)
	}
	return normalizeIPStr(string(raw)) == filter
}

type conntrackCandidate struct {
	entry ConntrackEntry
	total uint64
}

type conntrackMinHeap []conntrackCandidate

func (h conntrackMinHeap) Len() int           { return len(h) }
func (h conntrackMinHeap) Less(i, j int) bool { return h[i].total < h[j].total }
func (h conntrackMinHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *conntrackMinHeap) Push(x any)        { *h = append(*h, x.(conntrackCandidate)) }
func (h *conntrackMinHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}

// ParseConntrack parses Linux /proc/net/nf_conntrack text lines, retaining only the top limit
// entries by total bytes using a bounded min-heap.
func ParseConntrack(r io.Reader, ipFilter, protoFilter string, limit int) ([]ConntrackEntry, error) {
	ipFilter = normalizeIPStr(ipFilter)
	protoFilter = strings.ToUpper(strings.TrimSpace(protoFilter))
	if limit <= 0 {
		limit = 200
	} else if limit > 1000 {
		limit = 1000
	}

	var ipFilterBytes []byte
	filterIsIPv6 := false
	if ipFilter != "" {
		ipFilterBytes = []byte(ipFilter)
		filterIsIPv6 = strings.ContainsRune(ipFilter, ':')
	}

	h := make(conntrackMinHeap, 0, min(limit, 256))
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 512*1024)

	for scanner.Scan() {
		line := trimASCII(scanner.Bytes())
		if len(line) == 0 {
			continue
		}

		// Fast pre-filter for IPv4 substring before scanning tokens.
		if len(ipFilterBytes) > 0 && !filterIsIPv6 && !bytes.Contains(line, ipFilterBytes) {
			continue
		}

		// Typical format:
		// ipv4 2 tcp 6 431999 ESTABLISHED src=10.100.10.10 dst=142.250.183.14 sport=52341 dport=443 packets=10 bytes=1200 src=142.250.183.14 dst=203.0.113.1 sport=443 dport=52341 packets=12 bytes=5400 [ASSURED] ...
		_, rest := nextToken(line) // 0: family
		_, rest = nextToken(rest) // 1: family num
		protoTok, rest := nextToken(rest)
		if len(protoTok) == 0 {
			continue
		}
		if protoFilter != "" && !equalFoldASCII(protoTok, protoFilter) {
			continue
		}
		_, rest = nextToken(rest) // 3: proto num
		timeoutTok, rest := nextToken(rest)
		if len(timeoutTok) == 0 {
			continue
		}

		var stateTok []byte
		tok, nextRest := nextToken(rest)
		if len(tok) == 0 {
			continue
		}
		if bytes.IndexByte(tok, '=') < 0 && tok[0] != '[' {
			stateTok = tok
			rest = nextRest
		}

		var srcIP, dstIP, replySrcIP, replyDstIP []byte
		var srcPort, dstPort int
		var packetsSent, packetsRecv, bytesSent, bytesRecv uint64
		dir := 0 // 0 = original tuple, 1 = reply tuple
		seenSrc := 0

		for len(rest) > 0 {
			tok, rest = nextToken(rest)
			if len(tok) == 0 {
				break
			}
			eq := bytes.IndexByte(tok, '=')
			if eq <= 0 {
				continue
			}
			k := tok[:eq]
			v := tok[eq+1:]
			switch string(k) {
			case "src":
				if seenSrc == 0 {
					srcIP = v
					dir = 0
				} else {
					replySrcIP = v
					dir = 1
				}
				seenSrc++
			case "dst":
				if dir == 0 {
					dstIP = v
				} else {
					replyDstIP = v
				}
			case "sport":
				if dir == 0 {
					srcPort = int(parseUintBytes(v))
				}
			case "dport":
				if dir == 0 {
					dstPort = int(parseUintBytes(v))
				}
			case "packets":
				p := parseUintBytes(v)
				if dir == 0 {
					packetsSent = p
				} else {
					packetsRecv = p
				}
			case "bytes":
				b := parseUintBytes(v)
				if dir == 0 {
					bytesSent = b
				} else {
					bytesRecv = b
				}
			}
		}

		if len(srcIP) == 0 && len(dstIP) == 0 {
			continue
		}
		total := bytesSent + bytesRecv
		if len(h) == limit && total <= h[0].total {
			continue
		}
		if ipFilter != "" &&
			!matchIPBytes(srcIP, ipFilter, ipFilterBytes, filterIsIPv6) &&
			!matchIPBytes(dstIP, ipFilter, ipFilterBytes, filterIsIPv6) &&
			!matchIPBytes(replySrcIP, ipFilter, ipFilterBytes, filterIsIPv6) &&
			!matchIPBytes(replyDstIP, ipFilter, ipFilterBytes, filterIsIPv6) {
			continue
		}

		entry := ConntrackEntry{
			Protocol:    strings.ToUpper(string(protoTok)),
			State:       string(stateTok),
			SrcIP:       formatIPBytes(srcIP),
			SrcPort:     srcPort,
			DstIP:       formatIPBytes(dstIP),
			DstPort:     dstPort,
			BytesSent:   bytesSent,
			BytesRecv:   bytesRecv,
			PacketsSent: packetsSent,
			PacketsRecv: packetsRecv,
			TimeoutSec:  int(parseUintBytes(timeoutTok)),
		}

		cand := conntrackCandidate{entry: entry, total: total}
		if len(h) < limit {
			heap.Push(&h, cand)
		} else {
			h[0] = cand
			heap.Fix(&h, 0)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	sort.Slice(h, func(i, j int) bool {
		return h[i].total > h[j].total
	})
	entries := make([]ConntrackEntry, len(h))
	for i := range h {
		entries[i] = h[i].entry
	}
	return entries, nil
}

func formatIPBytes(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if bytes.IndexByte(b, ':') < 0 {
		return string(b)
	}
	return normalizeIPStr(string(b))
}
