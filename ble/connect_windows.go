package ble

import (
	"context"
	"fmt"
	"math"
	"time"

	"tinygo.org/x/bluetooth"
)

func windowsConnectTimeout(timeout time.Duration) (bluetooth.Duration, error) {
	// NewDuration truncates to uint16. Zero would silently select the default.
	const unit = 625 * time.Microsecond
	if timeout < unit || timeout > math.MaxUint16*unit {
		return 0, fmt.Errorf("蓝牙连接等待时间应在 %s 到 %s 之间", unit, math.MaxUint16*unit)
	}
	return bluetooth.NewDuration(timeout), nil
}

func (c *nativeClient) ConnectWithTimeout(ctx context.Context, address string, timeout time.Duration) (Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	wait, err := windowsConnectTimeout(timeout)
	if err != nil {
		return nil, err
	}
	s, err := c.connect(address, bluetooth.ConnectionParams{ConnectionTimeout: wait})
	if canceled := ctx.Err(); canceled != nil {
		if s != nil {
			_ = s.Disconnect()
		}
		return nil, canceled
	}
	return s, err
}
