//go:build !windows && !darwin

package ble

// BlueZ already supplies ServiceData via the normal scan callback.
func observeServiceData(func(string, string, []byte)) (func() error, error) {
	return nil, nil
}
