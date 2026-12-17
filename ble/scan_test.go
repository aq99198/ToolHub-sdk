//go:build !darwin

package ble

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestScanStopsOnceAndWaitsForStop(t *testing.T) {
	for _, cancelFirst := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		stopping, release, returned := make(chan struct{}), make(chan struct{}), make(chan error, 1)
		var calls atomic.Int32
		go func() {
			returned <- runScan(ctx, 15*time.Millisecond, nil, func() error {
				if cancelFirst {
					cancel()
				}
				<-stopping
				cancel()
				return nil
			}, func() error {
				if calls.Add(1) == 1 {
					close(stopping)
				}
				<-release
				return nil
			})
		}()
		<-stopping
		select {
		case <-returned:
			t.Fatal("adapter released while StopScan still running")
		case <-time.After(25 * time.Millisecond):
		}
		close(release)
		if err := <-returned; err != context.Canceled || calls.Load() != 1 {
			t.Fatal(err, calls.Load())
		}
		cancel()
	}
}

func TestFinishedScanDoesNotStopNextScan(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	stop := func() error { calls.Add(1); return nil }
	if err := runScan(ctx, time.Second, nil, func() error { return nil }, stop); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := runScan(ctx, time.Second, nil, func() error { t.Fatal("started canceled scan"); return nil }, stop); err != context.Canceled {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("unexpected stop")
	}
}

func TestCancelWhileStarting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	stopped := make(chan struct{})
	err := runScan(ctx, time.Second, ready, func() error {
		cancel()
		close(ready)
		<-stopped
		return nil
	}, func() error {
		select {
		case <-ready:
		default:
			t.Error("stop before startup")
		}
		close(stopped)
		return nil
	})
	if err != context.Canceled {
		t.Fatal(err)
	}
}
