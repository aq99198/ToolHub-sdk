//go:build !darwin

package serialport

import "go.bug.st/serial/enumerator"

// listNative returns all detailed serial ports using go.bug.st/serial/enumerator on Windows/Linux.
func listNative() ([]*PortDetails, error) {
	ports, err := enumerator.GetDetailedPortsList()
	if err != nil {
		return nil, err
	}
	out := make([]*PortDetails, 0, len(ports))
	for _, p := range ports {
		out = append(out, &PortDetails{
			Name:         p.Name,
			IsUSB:        p.IsUSB,
			VID:          p.VID,
			PID:          p.PID,
			SerialNumber: p.SerialNumber,
			Product:      p.Product,
		})
	}
	return out, nil
}
