//go:build !darwin

package ble

import (
	"context"
	"time"
)

// runScan gives the timeout and caller cancellation one stop callback. Wait for
// a running callback before releasing the adapter to the next scan.
func runScan(ctx context.Context, duration time.Duration, ready <-chan struct{}, scan, stop func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	start := time.Now()
	deadline, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	done := make(chan struct{})
	stopped := make(chan struct{})
	unregister := context.AfterFunc(deadline, func() {
		defer close(stopped)
		// On Windows Stop can report success before WinRT Start has taken
		// effect. Prefer the first advertisement as proof of readiness. On a
		// quiet radio allow startup time without waiting for a device forever.
		if grace := 250*time.Millisecond - time.Since(start); ready != nil && grace > 0 {
			select {
			case <-done:
				return
			case <-ready:
			case <-time.After(grace):
			}
		}
		// A cancellation may arrive before the adapter registers the scan.
		// Only retry a rejected request, never a successful StopScan.
		for {
			if err := stop(); err == nil || err.Error() != "bluetooth: there is no scan in progress" {
				return
			}
			select {
			case <-done:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	})
	err := scan()
	close(done)
	if !unregister() {
		<-stopped
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
