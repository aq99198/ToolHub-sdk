//go:build darwin

package serialport

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	reIOUSBHeader = regexp.MustCompile(`\+-o\s+`)
	reIOCallout   = regexp.MustCompile(`"IOCalloutDevice"\s*=\s*"([^"]+)"`)
	reIDVendor    = regexp.MustCompile(`"idVendor"\s*=\s*(\d+)`)
	reIDProduct   = regexp.MustCompile(`"idProduct"\s*=\s*(\d+)`)
	reUSBProduct  = regexp.MustCompile(`"USB Product Name"\s*=\s*"([^"]+)"`)
	reUSBSerial   = regexp.MustCompile(`"USB Serial Number"\s*=\s*"([^"]+)"`)
)

// listNative enumerates macOS serial ports without CGO by parsing `ioreg` USB serial trees
// and falling back to `/dev/cu.*` globbing.
func listNative() ([]*PortDetails, error) {
	byName := make(map[string]*PortDetails)

	if out, err := exec.Command("ioreg", "-r", "-c", "IOUSBHostDevice", "-l", "-w", "0").Output(); err == nil {
		parseIORegUSBSerials(string(out), byName)
	}

	if matches, err := filepath.Glob("/dev/cu.*"); err == nil {
		for _, dev := range matches {
			low := strings.ToLower(dev)
			if strings.Contains(low, "bluetooth") || strings.Contains(low, "debug-console") || strings.Contains(low, "wlan") {
				continue
			}
			if _, exists := byName[dev]; !exists {
				byName[dev] = &PortDetails{
					Name:    dev,
					IsUSB:   strings.Contains(low, "usb"),
					Product: filepath.Base(dev),
				}
			}
		}
	}

	res := make([]*PortDetails, 0, len(byName))
	for _, p := range byName {
		res = append(res, p)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Name < res[j].Name })
	return res, nil
}

func parseIORegUSBSerials(raw string, byName map[string]*PortDetails) {
	// Split top-level IOUSBHostDevice blocks (lines starting with "+-o " at column 0)
	lines := strings.Split(raw, "\n")
	var block strings.Builder
	flush := func() {
		txt := block.String()
		block.Reset()
		if txt == "" {
			return
		}
		devMatches := reIOCallout.FindAllStringSubmatch(txt, -1)
		if len(devMatches) == 0 {
			return
		}
		vid := ""
		if m := reIDVendor.FindStringSubmatch(txt); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				vid = fmt.Sprintf("%04x", n)
			}
		}
		pid := ""
		if m := reIDProduct.FindStringSubmatch(txt); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				pid = fmt.Sprintf("%04x", n)
			}
		}
		prod := ""
		if m := reUSBProduct.FindStringSubmatch(txt); len(m) == 2 {
			prod = strings.TrimSpace(m[1])
		}
		sn := ""
		if m := reUSBSerial.FindStringSubmatch(txt); len(m) == 2 {
			sn = strings.TrimSpace(m[1])
		}
		for _, dm := range devMatches {
			dev := strings.TrimSpace(dm[1])
			if dev == "" {
				continue
			}
			byName[dev] = &PortDetails{
				Name:         dev,
				IsUSB:        true,
				VID:          vid,
				PID:          pid,
				SerialNumber: sn,
				Product:      prod,
			}
		}
	}

	for _, line := range lines {
		if strings.HasPrefix(line, "+-o ") && reIOUSBHeader.MatchString(line) {
			flush()
		}
		block.WriteString(line)
		block.WriteByte('\n')
	}
	flush()
}
