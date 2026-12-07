package serialport

import (
	"regexp"
	"strings"

	"go.bug.st/serial"
)

// PortDetails describes an enumerated serial port with optional USB metadata.
// Field names match go.bug.st/serial/enumerator.PortDetails for drop-in compatibility.
type PortDetails struct {
	Name         string `json:"name"`
	IsUSB        bool   `json:"is_usb"`
	VID          string `json:"vid,omitempty"`
	PID          string `json:"pid,omitempty"`
	SerialNumber string `json:"serial_number,omitempty"`
	Product      string `json:"product,omitempty"`
}

// Mode is an alias of go.bug.st/serial.Mode so callers only need to import serialport.
type Mode = serial.Mode

// Port is an alias of go.bug.st/serial.Port.
type Port = serial.Port

var portNamePattern = regexp.MustCompile(`^(?i)(COM[1-9][0-9]*|/dev/tty(ACM|USB|S)[0-9]+|/dev/(cu|tty)\.[A-Za-z0-9._-]+)$`)

// IsValidPortName checks whether name looks like a valid Windows/macOS/Linux serial port path.
func IsValidPortName(name string) bool {
	return portNamePattern.MatchString(strings.TrimSpace(name))
}

// Open opens a serial port across Windows, macOS, and Linux with zero CGO.
func Open(portName string, mode *Mode) (Port, error) {
	if mode == nil {
		mode = &Mode{BaudRate: 115200}
	}
	return serial.Open(strings.TrimSpace(portName), mode)
}
