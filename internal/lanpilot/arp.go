package lanpilot

import (
	"bufio"
	"log"
	"os"
	"strconv"
	"strings"
)

type ArpCollector struct {
	filename string
}

func NewArpCollector(filename string) *ArpCollector {
	return &ArpCollector{
		filename: filename,
	}
}

type ArpDeviceEntry struct {
	IPAddr  string
	HWAddr  string
	Device  string
	Flag    int64
	IsValid bool
}

func (collector *ArpCollector) GetDevices() []ArpDeviceEntry {
	file, err := os.Open(collector.filename)
	if err != nil {
		log.Printf("warn: failed opening ARP table %s: %v", collector.filename, err)
		return nil
	}
	defer file.Close()

	var devices []ArpDeviceEntry
	scanner := bufio.NewScanner(file)
	firstLine := true

	for scanner.Scan() {
		if firstLine {
			firstLine = false
			continue
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) != 6 {
			continue
		}

		hwAddr := strings.ToLower(fields[3])
		if hwAddr == "00:00:00:00:00:00" {
			continue
		}

		ipAddr := fields[0]
		flag, err := strconv.ParseInt(fields[2], 0, 0)
		if err != nil {
			log.Printf("warn: error parsing ARP flag %q for %s: %v", fields[2], ipAddr, err)
			continue
		}
		devices = append(devices, ArpDeviceEntry{
			IPAddr:  ipAddr,
			HWAddr:  hwAddr,
			Device:  fields[5],
			Flag:    flag,
			IsValid: (flag & 0x2) != 0,
		})
	}
	if err := scanner.Err(); err != nil {
		log.Printf("warn: error scanning ARP table %s: %v", collector.filename, err)
	}

	return devices
}
