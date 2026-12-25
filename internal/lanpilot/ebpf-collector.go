package lanpilot

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/features"
	"github.com/cilium/ebpf/link"
)

const (
	ebpfBatchSize  = 256
	maxIPCacheSize = 4096
	ethProtoIPv4   = uint16(0x0800)
	ethProtoIPv6   = uint16(0x86DD)
)

type EbpfCollector struct {
	mu    sync.RWMutex
	objs  *ebpfCollectorObjects
	links []link.Link

	lanSubnetIP   uint32
	lanSubnetMask uint32

	collectErrors atomic.Uint64

	// Dedicated mutex guarding reusable batch lookup buffers and IP string cache.
	// Lock ordering: always acquire collectMu before mu.RLock().
	collectMu sync.Mutex
	numCPU    int
	batchKeys []ebpfCollectorPacketStatsKey
	batchVals []ebpfCollectorPacketStatsValue
	ipCache   map[uint32]string
}

func NewEbpfCollector() *EbpfCollector {
	return &EbpfCollector{
		lanSubnetIP:   0x0000640A,
		lanSubnetMask: 0x0000FFFF,
		ipCache:       make(map[uint32]string),
	}
}

func (collector *EbpfCollector) SetLANSubnet(lanSubnetIP uint32, lanSubnetMask uint32) {
	collector.mu.Lock()
	defer collector.mu.Unlock()
	collector.lanSubnetIP = lanSubnetIP
	collector.lanSubnetMask = lanSubnetMask
}

func (collector *EbpfCollector) CollectErrors() uint64 {
	return collector.collectErrors.Load()
}

type FlowStat struct {
	Direction string
	EthProto  string
	IPProto   string
	SrcIP     string
	DstIP     string
	Packets   uint64
	Bytes     uint64
}

func ethProtoName(proto uint16) string {
	switch proto {
	case ethProtoIPv4:
		return "IPv4"
	case ethProtoIPv6:
		return "IPv6"
	default:
		return "Unknown"
	}
}

func ipProtoName(proto uint8) string {
	switch proto {
	case 1:
		return "ICMPv4"
	case 2:
		return "IGMP"
	case 6:
		return "TCP"
	case 17:
		return "UDP"
	case 47:
		return "GRE"
	case 50:
		return "ESP"
	case 58:
		return "ICMPv6"
	default:
		return "Unknown"
	}
}

func (collector *EbpfCollector) ipToString(nn uint32) string {
	if nn == 0 {
		return "internet"
	}
	if s, ok := collector.ipCache[nn]; ok {
		return s
	}
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], nn)
	s := netip.AddrFrom4(b).String()
	if len(collector.ipCache) >= maxIPCacheSize {
		clear(collector.ipCache)
	}
	collector.ipCache[nn] = s
	return s
}

func (collector *EbpfCollector) appendFlow(flows []FlowStat, direction string, key ebpfCollectorPacketStatsKey, packets, bytes uint64) []FlowStat {
	var srcIP, dstIP string
	if key.EthProto == ethProtoIPv6 {
		srcIP = "ipv6"
		dstIP = "ipv6"
	} else {
		srcIP = collector.ipToString(key.Srcip)
		dstIP = collector.ipToString(key.Dstip)
	}
	return append(flows, FlowStat{
		Direction: direction,
		EthProto:  ethProtoName(key.EthProto),
		IPProto:   ipProtoName(key.IpProto),
		SrcIP:     srcIP,
		DstIP:     dstIP,
		Packets:   packets,
		Bytes:     bytes,
	})
}

func (collector *EbpfCollector) ensureBatchBuffers() error {
	if collector.numCPU <= 0 {
		n, err := ebpf.PossibleCPU()
		if err != nil {
			return err
		}
		if n <= 0 {
			n = 1
		}
		collector.numCPU = n
	}
	if len(collector.batchKeys) != ebpfBatchSize {
		collector.batchKeys = make([]ebpfCollectorPacketStatsKey, ebpfBatchSize)
		collector.batchVals = make([]ebpfCollectorPacketStatsValue, ebpfBatchSize*collector.numCPU)
	}
	return nil
}

func (collector *EbpfCollector) collectIterate(direction string, packetStats *ebpf.Map, flows []FlowStat) []FlowStat {
	iter := packetStats.Iterate()
	var key ebpfCollectorPacketStatsKey
	var perCPU []ebpfCollectorPacketStatsValue
	for iter.Next(&key, &perCPU) {
		var packets, bytes uint64
		for _, cpuVal := range perCPU {
			packets += cpuVal.Packets
			bytes += cpuVal.Bytes
		}
		flows = collector.appendFlow(flows, direction, key, packets, bytes)
	}
	if err := iter.Err(); err != nil {
		collector.collectErrors.Add(1)
		log.Printf("Map lookup failed for %s traffic: %v", direction, err)
	}
	return flows
}

func (collector *EbpfCollector) collectBatch(direction string, packetStats *ebpf.Map, flows []FlowStat) []FlowStat {
	if packetStats == nil {
		return flows
	}
	if err := collector.ensureBatchBuffers(); err != nil {
		return collector.collectIterate(direction, packetStats, flows)
	}

	numCPU := collector.numCPU
	keys := collector.batchKeys
	vals := collector.batchVals
	var cursor ebpf.MapBatchCursor
	seenAny := false

	for {
		n, err := packetStats.BatchLookup(&cursor, keys, vals, nil)
		for i := range n {
			var packets, bytes uint64
			base := i * numCPU
			for c := range numCPU {
				packets += vals[base+c].Packets
				bytes += vals[base+c].Bytes
			}
			flows = collector.appendFlow(flows, direction, keys[i], packets, bytes)
		}
		if n > 0 {
			seenAny = true
		}
		if errors.Is(err, ebpf.ErrKeyNotExist) {
			break
		}
		if err != nil {
			if !seenAny && errors.Is(err, ebpf.ErrNotSupported) {
				return collector.collectIterate(direction, packetStats, flows)
			}
			collector.collectErrors.Add(1)
			log.Printf("Map batch lookup failed for %s traffic: %v", direction, err)
			break
		}
	}
	return flows
}

func (collector *EbpfCollector) GetFlowStats() []FlowStat {
	collector.collectMu.Lock()
	defer collector.collectMu.Unlock()

	collector.mu.RLock()
	defer collector.mu.RUnlock()

	if collector.objs == nil {
		return nil
	}
	var flows []FlowStat
	flows = collector.collectBatch("ingress", collector.objs.PacketStatsIngress, flows)
	flows = collector.collectBatch("egress", collector.objs.PacketStatsEgress, flows)
	return flows
}

func (collector *EbpfCollector) Load() error {
	collector.collectMu.Lock()
	defer collector.collectMu.Unlock()

	collector.mu.Lock()
	defer collector.mu.Unlock()

	spec, err := loadEbpfCollector()
	if err != nil {
		return err
	}

	lanSubnetIPVar, ok := spec.Variables["lan_subnet_ip"]
	if !ok {
		return fmt.Errorf("missing eBPF variable: lan_subnet_ip")
	}
	if err := lanSubnetIPVar.Set(collector.lanSubnetIP); err != nil {
		return fmt.Errorf("set eBPF lan_subnet_ip: %w", err)
	}

	lanSubnetMaskVar, ok := spec.Variables["lan_subnet_mask"]
	if !ok {
		return fmt.Errorf("missing eBPF variable: lan_subnet_mask")
	}
	if err := lanSubnetMaskVar.Set(collector.lanSubnetMask); err != nil {
		return fmt.Errorf("set eBPF lan_subnet_mask: %w", err)
	}

	objs := &ebpfCollectorObjects{}
	if err := spec.LoadAndAssign(objs, nil); err != nil {
		return err
	}
	collector.objs = objs
	_ = collector.ensureBatchBuffers()
	return nil
}

func (collector *EbpfCollector) Close() {
	collector.mu.Lock()
	defer collector.mu.Unlock()

	for _, l := range collector.links {
		if l != nil {
			_ = l.Close()
		}
	}
	collector.links = nil
	if collector.objs != nil {
		_ = collector.objs.Close()
		collector.objs = nil
	}
}

func (collector *EbpfCollector) Attach(iface *net.Interface) error {
	collector.mu.Lock()
	defer collector.mu.Unlock()

	if collector.objs == nil {
		return fmt.Errorf("eBPF objects not loaded")
	}
	err := features.HaveProgramType(ebpf.SchedACT)
	if errors.Is(err, ebpf.ErrNotSupported) {
		return fmt.Errorf("SchedACT not supported on this kernel")
	}
	if err != nil {
		return fmt.Errorf("error checking SchedACT support: %w", err)
	}

	ingressLink, err := link.AttachTCX(link.TCXOptions{
		Program:   collector.objs.TcPacketCounterIngress,
		Attach:    ebpf.AttachTCXIngress,
		Interface: iface.Index,
	})
	if err != nil {
		return fmt.Errorf("could not attach TCX ingress program: %w", err)
	}

	egressLink, err := link.AttachTCX(link.TCXOptions{
		Program:   collector.objs.TcPacketCounterEgress,
		Attach:    ebpf.AttachTCXEgress,
		Interface: iface.Index,
	})
	if err != nil {
		_ = ingressLink.Close()
		return fmt.Errorf("could not attach TCX egress program: %w", err)
	}

	collector.links = append(collector.links, ingressLink, egressLink)
	return nil
}
