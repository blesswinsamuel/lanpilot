package oui

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"slices"
	"strings"
	"sync"
)

//go:embed oui.tsv.gz
var ouiGZ []byte

type ouiEntry struct {
	prefix uint32
	off    uint32
	length uint16
}

var (
	loadOnce   sync.Once
	entries    []ouiEntry
	vendorBlob string
)

func load() {
	zr, err := gzip.NewReader(bytes.NewReader(ouiGZ))
	if err != nil {
		return
	}
	defer zr.Close()

	var blob strings.Builder
	blob.Grow(256 * 1024)
	offsets := make(map[string]uint32, 16384)
	out := make([]ouiEntry, 0, 40000)

	scanner := bufio.NewScanner(zr)
	for scanner.Scan() {
		line := scanner.Bytes()
		tab := bytes.IndexByte(line, '\t')
		if tab != 6 || tab+1 >= len(line) {
			continue
		}
		prefix, ok := parseHex6(line[:6])
		if !ok {
			continue
		}
		vendor := string(line[tab+1:])
		if len(vendor) > 0xffff {
			vendor = vendor[:0xffff]
		}
		off, exists := offsets[vendor]
		if !exists {
			off = uint32(blob.Len())
			blob.WriteString(vendor)
			offsets[vendor] = off
		}
		out = append(out, ouiEntry{
			prefix: prefix,
			off:    off,
			length: uint16(len(vendor)),
		})
	}

	vendorBlob = blob.String()
	entries = out
}

func hexDigit(c byte) (uint32, bool) {
	switch {
	case c >= '0' && c <= '9':
		return uint32(c - '0'), true
	case c >= 'a' && c <= 'f':
		return uint32(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return uint32(c-'A') + 10, true
	default:
		return 0, false
	}
}

func parseHex6(b []byte) (uint32, bool) {
	var v uint32
	for i := range 6 {
		d, ok := hexDigit(b[i])
		if !ok {
			return 0, false
		}
		v = (v << 4) | d
	}
	return v, true
}

func parsePrefix(addr string) (uint32, bool) {
	var v uint32
	count := 0
	for i := 0; i < len(addr) && count < 6; i++ {
		c := addr[i]
		if c == ':' || c == '-' || c == '.' {
			continue
		}
		d, ok := hexDigit(c)
		if !ok {
			return 0, false
		}
		v = (v << 4) | d
		count++
	}
	return v, count == 6
}

// Vendor returns the hardware vendor name for an OUI or MAC address, or "" if unknown.
func Vendor(addr string) string {
	prefix, ok := parsePrefix(addr)
	if !ok {
		return ""
	}
	loadOnce.Do(load)

	idx, found := slices.BinarySearchFunc(entries, prefix, func(e ouiEntry, target uint32) int {
		switch {
		case e.prefix < target:
			return -1
		case e.prefix > target:
			return 1
		default:
			return 0
		}
	})
	if !found {
		return ""
	}
	e := entries[idx]
	return vendorBlob[e.off : e.off+uint32(e.length)]
}
