package serialport

import "testing"

func TestIsValidPortName(t *testing.T) {
	valid := []string{
		"COM1", "COM23", "com5",
		"/dev/ttyUSB0", "/dev/ttyACM1",
		"/dev/cu.usbmodem14101", "/dev/cu.SLAB_USBtoUART", "/dev/tty.usbserial-0001",
	}
	for _, v := range valid {
		if !IsValidPortName(v) {
			t.Errorf("expected %q to be valid", v)
		}
	}
	invalid := []string{"", "COM0", "/etc/passwd", "COM1; rm -rf /", "/dev/null"}
	for _, v := range invalid {
		if IsValidPortName(v) {
			t.Errorf("expected %q to be invalid", v)
		}
	}
}
