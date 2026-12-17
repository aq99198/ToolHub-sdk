//go:build darwin

package ble

import (
	"context"
	"sync"
	"time"

	"github.com/aq99198/ToolHub-sdk/blebridge"
)

type darwinClient struct {
	bridge *blebridge.Client
}

func newPlatformClient() (ServiceDataClient, error) {
	c, err := blebridge.FromEnv()
	if err != nil {
		return nil, err
	}
	return &darwinClient{bridge: c}, nil
}

func (c *darwinClient) Scan(ctx context.Context, duration time.Duration) ([]Device, error) {
	list, err := c.bridge.Scan(ctx, duration)
	if err != nil {
		return nil, err
	}
	out := make([]Device, 0, len(list))
	for _, d := range list {
		out = append(out, Device(d))
	}
	return out, nil
}

func (c *darwinClient) ScanWithServiceData(ctx context.Context, duration time.Duration) ([]DeviceWithServiceData, error) {
	list, err := c.bridge.ScanWithServiceData(ctx, duration)
	if err != nil {
		return nil, err
	}
	out := make([]DeviceWithServiceData, 0, len(list))
	for _, d := range list {
		out = append(out, DeviceWithServiceData{Device: Device(d.ScanDevice), ServiceData: d.ServiceData})
	}
	return out, nil
}

func (c *darwinClient) Connect(ctx context.Context, address string) (Session, error) {
	res, err := c.bridge.Connect(ctx, address)
	if err != nil {
		return nil, err
	}
	evCtx, cancel := context.WithCancel(context.Background())
	s := &darwinSession{
		bridge:    c.bridge,
		sessionID: res.SessionID,
		address:   res.Address,
		name:      res.Name,
		events:    make(chan Event, 256),
		cancel:    cancel,
	}
	go func() {
		_ = c.bridge.WatchEvents(evCtx, res.SessionID, func(ev blebridge.Event) {
			select {
			case s.events <- Event{
				Type:               ev.Type,
				Address:            ev.Address,
				ServiceUUID:        ev.ServiceUUID,
				CharacteristicUUID: ev.CharacteristicUUID,
				DataBase64:         ev.DataBase64,
			}:
			default:
			}
		})
	}()
	return s, nil
}

type darwinSession struct {
	bridge    *blebridge.Client
	sessionID string
	address   string
	name      string
	events    chan Event
	mu        sync.Mutex
	cancel    context.CancelFunc
	closed    bool
}

func (s *darwinSession) Address() string      { return s.address }
func (s *darwinSession) Name() string         { return s.name }
func (s *darwinSession) Events() <-chan Event { return s.events }

func (s *darwinSession) Discover(ctx context.Context, serviceUUIDs []string) ([]Service, error) {
	svcs, err := s.bridge.Discover(ctx, s.sessionID, serviceUUIDs)
	if err != nil {
		return nil, err
	}
	out := make([]Service, 0, len(svcs))
	for _, sv := range svcs {
		out = append(out, Service{UUID: sv.UUID, Characteristics: sv.Characteristics})
	}
	return out, nil
}

func (s *darwinSession) Subscribe(ctx context.Context, serviceUUID, charUUID string) error {
	return s.bridge.Subscribe(ctx, s.sessionID, serviceUUID, charUUID)
}

func (s *darwinSession) Read(ctx context.Context, serviceUUID, charUUID string, maxBytes int) ([]byte, error) {
	return s.bridge.Read(ctx, s.sessionID, serviceUUID, charUUID, maxBytes)
}

func (s *darwinSession) Write(ctx context.Context, serviceUUID, charUUID string, data []byte, withoutResponse bool) (int, error) {
	return s.bridge.Write(ctx, s.sessionID, serviceUUID, charUUID, data, withoutResponse)
}

func (s *darwinSession) Disconnect() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return s.bridge.Disconnect(s.sessionID)
}
