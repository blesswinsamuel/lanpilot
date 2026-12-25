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
		return nil
	}
	defer file.Close()

	var devices []ArpDeviceEntry
	scanner := bufio.NewScanner(file)

	for scanner.Scan() {
		line := scanner.Text()
		fields := strings.Fields(line)
		if len(fields) != 6 {
			continue
		}

		hwAddr := fields[3]
		if hwAddr == "00:00:00:00:00:00" {
			continue
		}

		ipAddr := fields[0]
		flag, err := strconv.ParseInt(fields[2], 0, 0)
		if err != nil {
			log.Printf("Error parsing flag: %v", err)
		}
		device := fields[5]
		devices = append(devices, ArpDeviceEntry{
			IPAddr:  ipAddr,
			HWAddr:  hwAddr,
			Device:  device,
			Flag:    flag,
			IsValid: flag == 2,
		})
	}

	return devices
}
