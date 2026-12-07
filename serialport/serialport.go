package serialport

// PortDetails describes an enumerated serial port with optional USB metadata.
// Field names match go.bug.st/serial/enumerator.PortDetails for drop-in compatibility.
type PortDetails struct {
	Name         string
	IsUSB        bool
	VID          string
	PID          string
	SerialNumber string
	Product      string
}
