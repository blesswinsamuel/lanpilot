package lanpilot

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"sync"
	"sync/atomic"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/features"
	"github.com/cilium/ebpf/link"
	"github.com/google/gopacket/layers"
)

type EbpfCollector struct {
	mu    sync.RWMutex
	objs  *ebpfCollectorObjects
	links []link.Link

	lanSubnetIP   uint32
	lanSubnetMask uint32

	collectErrors atomic.Uint64
}

func NewEbpfCollector() *EbpfCollector {
	return &EbpfCollector{
		lanSubnetIP:   0x0000640A,
		lanSubnetMask: 0x0000FFFF,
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

func (collector *EbpfCollector) GetFlowStats() []FlowStat {
	collector.mu.RLock()
	defer collector.mu.RUnlock()

	if collector.objs == nil {
		return nil
	}
	var flows []FlowStat
	collect := func(trafficDirection string, packetStats *ebpf.Map) {
		if packetStats == nil {
			return
		}
		iter := packetStats.Iterate()
		var key ebpfCollectorPacketStatsKey
		var perCPU []ebpfCollectorPacketStatsValue
		for iter.Next(&key, &perCPU) {
			var packets, bytes uint64
			for _, cpuVal := range perCPU {
				packets += cpuVal.Packets
				bytes += cpuVal.Bytes
			}
			var srcIP, dstIP string
			if layers.EthernetType(key.EthProto) == layers.EthernetTypeIPv6 {
				srcIP = "ipv6"
				dstIP = "ipv6"
			} else {
				if key.Srcip == 0 {
					srcIP = "internet"
				} else {
					srcIP = int2ip4(key.Srcip).String()
				}
				if key.Dstip == 0 {
					dstIP = "internet"
				} else {
					dstIP = int2ip4(key.Dstip).String()
				}
			}

			flows = append(flows, FlowStat{
				Direction: trafficDirection,
				EthProto:  layers.EthernetType(key.EthProto).String(),
				IPProto:   layers.IPProtocol(key.IpProto).String(),
				SrcIP:     srcIP,
				DstIP:     dstIP,
				Packets:   packets,
				Bytes:     bytes,
			})
		}
		if err := iter.Err(); err != nil {
			collector.collectErrors.Add(1)
			log.Printf("Map lookup failed for %s traffic: %v", trafficDirection, err)
		}
	}
	collect("ingress", collector.objs.PacketStatsIngress)
	collect("egress", collector.objs.PacketStatsEgress)
	return flows
}

func (collector *EbpfCollector) Load() error {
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

func int2ip4(nn uint32) net.IP {
	ip := make(net.IP, 4)
	binary.LittleEndian.PutUint32(ip, nn)
	return ip
}
