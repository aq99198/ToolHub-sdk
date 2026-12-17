package ble

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWindowsConnectTimeout(t *testing.T) {
	const unit = 625 * time.Microsecond
	for _, tc := range []struct {
		wait time.Duration
		want uint16
	}{
		{unit, 1},
		{25 * time.Second, 40000},
		{65535 * unit, 65535},
	} {
		got, err := windowsConnectTimeout(tc.wait)
		if err != nil || uint16(got) != tc.want {
			t.Fatalf("%v: got %d, %v", tc.wait, got, err)
		}
	}
	for _, wait := range []time.Duration{-1, 0, unit - 1, 65535*unit + 1, time.Minute} {
		if _, err := windowsConnectTimeout(wait); err == nil {
			t.Fatalf("accepted %v", wait)
		}
	}
}

func TestWindowsConnectCanceledBeforeAdapter(t *testing.T) {
	client, err := NewServiceDataClient()
	if err != nil {
		t.Fatal(err)
	}
	c, ok := client.(TimeoutConnector)
	if !ok {
		t.Fatal("Windows client lacks timeout support")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if s, err := c.ConnectWithTimeout(ctx, "", time.Second); s != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("session=%v err=%v", s, err)
	}
}
