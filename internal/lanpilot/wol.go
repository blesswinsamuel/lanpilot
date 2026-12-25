package lanpilot

import (
	"errors"
	"fmt"
	"net"
	"strings"
)

const wolPort = 9

// WakeOnLanResult holds the result of a Wake-on-LAN dispatch.
type WakeOnLanResult struct {
	MAC           string
	BroadcastAddr string
	Interface     string
	BytesSent     int
}

// BuildMagicPacket constructs a 102-byte AMD Magic Packet payload for the specified MAC address.
func BuildMagicPacket(mac net.HardwareAddr) ([]byte, error) {
	if len(mac) != 6 {
		return nil, fmt.Errorf("invalid MAC address length: expected 6 bytes, got %d", len(mac))
	}

	isAllZero := true
	for _, b := range mac {
		if b != 0 {
			isAllZero = false
			break
		}
	}
	if isAllZero {
		return nil, errors.New("all-zero MAC address is invalid for Wake-on-LAN")
	}
	if mac[0]&1 != 0 {
		return nil, errors.New("multicast/broadcast MAC address is invalid for Wake-on-LAN")
	}

	pkt := make([]byte, 0, 6+(16*6))
	for i := 0; i < 6; i++ {
		pkt = append(pkt, 0xFF)
	}
	for i := 0; i < 16; i++ {
		pkt = append(pkt, mac...)
	}
	return pkt, nil
}

// CalculateBroadcastIP computes the directed broadcast address for a given IPNet.
func CalculateBroadcastIP(ipNet *net.IPNet) net.IP {
	ip := ipNet.IP.To4()
	if ip == nil || len(ipNet.Mask) != 4 {
		return nil
	}
	bcast := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		bcast[i] = ip[i] | ^ipNet.Mask[i]
	}
	return bcast
}

// FindInterfaceBroadcast finds the broadcast IPv4 address for a named network interface.
func FindInterfaceBroadcast(ifaceName string) (net.IP, error) {
	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return nil, err
	}
	if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagBroadcast == 0 {
		return nil, fmt.Errorf("interface %q is not up/broadcast-capable", ifaceName)
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return nil, err
	}
	for _, addr := range addrs {
		if ipNet, ok := addr.(*net.IPNet); ok {
			if ipNet.IP.To4() != nil && !ipNet.IP.IsLoopback() {
				if bcast := CalculateBroadcastIP(ipNet); bcast != nil {
					return bcast, nil
				}
			}
		}
	}
	return nil, fmt.Errorf("no IPv4 broadcast address found for interface %q", ifaceName)
}

// ResolveBroadcastTarget determines the destination broadcast IP and interface for a WoL packet.
func ResolveBroadcastTarget(ifaceName, targetIPStr, fallbackSubnetCIDR string) (net.IP, string) {
	if ifaceName != "" {
		if bcast, err := FindInterfaceBroadcast(ifaceName); err == nil {
			return bcast, ifaceName
		}
	}

	if targetIPStr != "" {
		targetIP := net.ParseIP(strings.TrimSpace(targetIPStr)).To4()
		if targetIP != nil {
			ifaces, err := net.Interfaces()
			if err == nil {
				for _, ifc := range ifaces {
					addrs, err := ifc.Addrs()
					if err != nil {
						continue
					}
					for _, addr := range addrs {
						if ipNet, ok := addr.(*net.IPNet); ok && ipNet.IP.To4() != nil {
							if ipNet.Contains(targetIP) {
								if bcast := CalculateBroadcastIP(ipNet); bcast != nil {
									return bcast, ifc.Name
								}
							}
						}
					}
				}
			}
		}
	}

	if fallbackSubnetCIDR != "" {
		_, ipNet, err := net.ParseCIDR(strings.TrimSpace(fallbackSubnetCIDR))
		if err == nil && ipNet != nil {
			if bcast := CalculateBroadcastIP(ipNet); bcast != nil {
				return bcast, ifaceName
			}
		}
	}

	return net.IPv4bcast, ifaceName
}

// SendWakeOnLan generates and transmits a Wake-on-LAN magic packet on UDP port 9.
func SendWakeOnLan(
	macStr string,
	targetIPStr string,
	ifaceName string,
	fallbackSubnetCIDR string,
) (*WakeOnLanResult, error) {
	hwAddr, err := net.ParseMAC(strings.TrimSpace(macStr))
	if err != nil {
		return nil, fmt.Errorf("invalid MAC address %q: %w", macStr, err)
	}

	packet, err := BuildMagicPacket(hwAddr)
	if err != nil {
		return nil, err
	}

	bcastIP, resolvedIface := ResolveBroadcastTarget(ifaceName, targetIPStr, fallbackSubnetCIDR)
	dstAddr := &net.UDPAddr{
		IP:   bcastIP,
		Port: wolPort,
	}

	var localAddr *net.UDPAddr
	if resolvedIface != "" {
		if ifc, err := net.InterfaceByName(resolvedIface); err == nil {
			if addrs, err := ifc.Addrs(); err == nil {
				for _, addr := range addrs {
					if ipNet, ok := addr.(*net.IPNet); ok {
						if ip4 := ipNet.IP.To4(); ip4 != nil && !ip4.IsLoopback() {
							localAddr = &net.UDPAddr{IP: ip4}
							break
						}
					}
				}
			}
		}
	}

	conn, err := net.DialUDP("udp4", localAddr, dstAddr)
	if err != nil {
		return nil, fmt.Errorf("failed to open UDP broadcast socket: %w", err)
	}
	defer conn.Close()

	n, err := conn.Write(packet)
	if err != nil {
		return nil, fmt.Errorf("failed to send magic packet to %s: %w", dstAddr.String(), err)
	}

	if !bcastIP.Equal(net.IPv4bcast) {
		limitedDst := &net.UDPAddr{
			IP:   net.IPv4bcast,
			Port: wolPort,
		}
		if lConn, lErr := net.DialUDP("udp4", localAddr, limitedDst); lErr == nil {
			_, _ = lConn.Write(packet)
			_ = lConn.Close()
		}
	}

	return &WakeOnLanResult{
		MAC:           hwAddr.String(),
		BroadcastAddr: dstAddr.String(),
		Interface:     resolvedIface,
		BytesSent:     n,
	}, nil
}
