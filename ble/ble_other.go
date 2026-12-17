//go:build !darwin

package ble

import (
	"context"
	"encoding/base64"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"tinygo.org/x/bluetooth"
)

type nativeClient struct {
	mu      sync.Mutex
	scanMu  sync.Mutex
	adapter *bluetooth.Adapter
	enabled bool
	found   map[string]bluetooth.ScanResult
	active  map[string]*nativeSession
}

var (
	sharedOnce   sync.Once
	sharedClient *nativeClient
)

func newPlatformClient() (ServiceDataClient, error) {
	sharedOnce.Do(func() {
		sharedClient = &nativeClient{
			adapter: bluetooth.DefaultAdapter,
			found:   make(map[string]bluetooth.ScanResult),
			active:  make(map[string]*nativeSession),
		}
	})
	return sharedClient, nil
}

func (c *nativeClient) ensureAdapter() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.enabled {
		return nil
	}
	if err := c.adapter.Enable(); err != nil {
		return fmt.Errorf("初始化系统蓝牙适配器失败: %w", err)
	}
	c.adapter.SetConnectHandler(func(dev bluetooth.Device, connected bool) {
		if connected {
			return
		}
		key := strings.ToLower(strings.TrimSpace(dev.Address.String()))
		c.mu.Lock()
		sess := c.active[key]
		c.mu.Unlock()
		if sess != nil {
			sess.emit(Event{Type: "disconnected", Address: sess.address})
		}
	})
	c.enabled = true
	return nil
}

func (c *nativeClient) Scan(ctx context.Context, duration time.Duration) ([]Device, error) {
	return c.scan(ctx, duration, nil)
}

func (c *nativeClient) ScanWithServiceData(ctx context.Context, duration time.Duration) ([]DeviceWithServiceData, error) {
	data := make(map[string]map[string][]byte)
	devices, err := c.scan(ctx, duration, data)
	if err != nil {
		return nil, err
	}
	out := make([]DeviceWithServiceData, 0, len(devices))
	for _, d := range devices {
		payloads := data[strings.ToLower(d.Address)]
		if payloads == nil {
			payloads = make(map[string][]byte)
		}
		out = append(out, DeviceWithServiceData{Device: d, ServiceData: payloads})
	}
	return out, nil
}

func (c *nativeClient) scan(ctx context.Context, duration time.Duration, serviceData map[string]map[string][]byte) ([]Device, error) {
	if !c.scanMu.TryLock() {
		return nil, fmt.Errorf("蓝牙扫描正在进行中")
	}
	defer c.scanMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := c.ensureAdapter(); err != nil {
		return nil, err
	}
	if duration <= 0 {
		duration = 4 * time.Second
	}
	var rmu sync.Mutex
	results := make(map[string]Device)
	var finishObserver func() error
	if serviceData != nil {
		// Scan responses may arrive before the main callback reports a name.
		var err error
		finishObserver, err = observeServiceData(func(key, uuid string, payload []byte) {
			rmu.Lock()
			defer rmu.Unlock()
			if serviceData != nil {
				mergeServiceData(serviceData, key, uuid, payload)
			}
		})
		if err != nil {
			return nil, fmt.Errorf("启动蓝牙 Service Data 监听失败: %w", err)
		}
	}

	var ready chan struct{}
	var first sync.Once
	if runtime.GOOS == "windows" {
		ready = make(chan struct{})
	}
	onResult := func(_ *bluetooth.Adapter, sr bluetooth.ScanResult) {
		if ready != nil {
			first.Do(func() { close(ready) })
		}
		addr := strings.TrimSpace(sr.Address.String())
		if addr == "" {
			return
		}
		key := strings.ToLower(addr)
		c.mu.Lock()
		c.found[key] = sr
		c.mu.Unlock()

		var svcs []string
		var mfg map[string]string
		if sr.AdvertisementPayload != nil {
			for _, u := range sr.AdvertisementPayload.ServiceUUIDs() {
				svcs = append(svcs, strings.ToLower(u.String()))
			}
			for _, elem := range sr.AdvertisementPayload.ManufacturerData() {
				if mfg == nil {
					mfg = make(map[string]string)
				}
				mfg[fmt.Sprintf("0x%04x", elem.CompanyID)] = base64.StdEncoding.EncodeToString(elem.Data)
			}
		}

		rmu.Lock()
		prev, ok := results[key]
		var name string
		if sr.AdvertisementPayload != nil {
			name = strings.TrimSpace(sr.LocalName())
			if serviceData != nil {
				for _, elem := range sr.ServiceData() {
					mergeServiceData(serviceData, key, elem.UUID.String(), elem.Data)
				}
			}
		}
		if name == "" && ok {
			name = prev.Name
		}
		if len(svcs) == 0 && ok {
			svcs = prev.ServiceUUIDs
		}
		if len(mfg) == 0 && ok {
			mfg = prev.ManufacturerData
		}
		results[key] = Device{
			Address:          addr,
			Name:             name,
			RSSI:             sr.RSSI,
			ServiceUUIDs:     svcs,
			ManufacturerData: mfg,
		}
		rmu.Unlock()
	}
	err := runScan(ctx, duration, ready, func() error { return c.adapter.Scan(onResult) }, c.adapter.StopScan)
	if finishObserver != nil {
		if observerErr := finishObserver(); observerErr != nil && err == nil {
			return nil, observerErr
		}
	}
	if err != nil {
		return nil, err
	}

	rmu.Lock()
	list := make([]Device, 0, len(results))
	for _, d := range results {
		list = append(list, d)
	}
	// Ignore any final in-flight callback after handing the maps to the caller.
	serviceData = nil
	rmu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].RSSI > list[j].RSSI })
	return list, nil
}

func (c *nativeClient) Connect(_ context.Context, address string) (Session, error) {
	return c.connect(address, bluetooth.ConnectionParams{})
}

func (c *nativeClient) connect(address string, params bluetooth.ConnectionParams) (Session, error) {
	if err := c.ensureAdapter(); err != nil {
		return nil, err
	}
	addrStr := strings.TrimSpace(address)
	key := strings.ToLower(addrStr)
	c.mu.Lock()
	sr, ok := c.found[key]
	c.mu.Unlock()

	var target bluetooth.Address
	name := ""
	if ok {
		target = sr.Address
		name = sr.LocalName()
	} else {
		mac, err := bluetooth.ParseMAC(addrStr)
		if err != nil {
			return nil, fmt.Errorf("无效的蓝牙 MAC 地址 %q（请先扫描设备）: %w", addrStr, err)
		}
		target = bluetooth.Address{MACAddress: bluetooth.MACAddress{MAC: mac}}
	}

	dev, err := c.adapter.Connect(target, params)
	if err != nil {
		return nil, fmt.Errorf("连接蓝牙设备失败: %w", err)
	}
	s := &nativeSession{
		parent:  c,
		key:     key,
		address: addrStr,
		name:    name,
		device:  dev,
		chars:   make(map[string]bluetooth.DeviceCharacteristic),
		events:  make(chan Event, 256),
	}
	c.mu.Lock()
	c.active[key] = s
	c.mu.Unlock()
	return s, nil
}

type nativeSession struct {
	parent  *nativeClient
	key     string
	address string
	name    string
	device  bluetooth.Device
	mu      sync.Mutex
	chars   map[string]bluetooth.DeviceCharacteristic
	events  chan Event
}

func (s *nativeSession) Address() string      { return s.address }
func (s *nativeSession) Name() string         { return s.name }
func (s *nativeSession) Events() <-chan Event { return s.events }

func (s *nativeSession) emit(ev Event) {
	select {
	case s.events <- ev:
	default:
	}
}

func (s *nativeSession) Discover(_ context.Context, serviceUUIDs []string) ([]Service, error) {
	var filter []bluetooth.UUID
	for _, raw := range serviceUUIDs {
		if u, err := bluetooth.ParseUUID(strings.TrimSpace(raw)); err == nil {
			filter = append(filter, u)
		}
	}
	svcs, err := s.device.DiscoverServices(filter)
	if err != nil {
		return nil, err
	}
	out := make([]Service, 0, len(svcs))
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, svc := range svcs {
		su := strings.ToLower(svc.UUID().String())
		chars, err := svc.DiscoverCharacteristics(nil)
		if err != nil {
			continue
		}
		cList := make([]string, 0, len(chars))
		for _, ch := range chars {
			cu := strings.ToLower(ch.UUID().String())
			s.chars[su+"/"+cu] = ch
			cList = append(cList, cu)
		}
		out = append(out, Service{UUID: su, Characteristics: cList})
	}
	return out, nil
}

func (s *nativeSession) findChar(svcUUID, charUUID string) (bluetooth.DeviceCharacteristic, error) {
	su := strings.ToLower(strings.TrimSpace(svcUUID))
	cu := strings.ToLower(strings.TrimSpace(charUUID))
	s.mu.Lock()
	if ch, ok := s.chars[su+"/"+cu]; ok {
		s.mu.Unlock()
		return ch, nil
	}
	s.mu.Unlock()

	suid, err := bluetooth.ParseUUID(su)
	if err != nil {
		return bluetooth.DeviceCharacteristic{}, fmt.Errorf("无效的 Service UUID: %s", svcUUID)
	}
	cuid, err := bluetooth.ParseUUID(cu)
	if err != nil {
		return bluetooth.DeviceCharacteristic{}, fmt.Errorf("无效的 Characteristic UUID: %s", charUUID)
	}
	svcs, err := s.device.DiscoverServices([]bluetooth.UUID{suid})
	if err != nil || len(svcs) == 0 {
		return bluetooth.DeviceCharacteristic{}, fmt.Errorf("未找到 GATT 服务 %s", svcUUID)
	}
	chars, err := svcs[0].DiscoverCharacteristics([]bluetooth.UUID{cuid})
	if err != nil || len(chars) == 0 {
		return bluetooth.DeviceCharacteristic{}, fmt.Errorf("未找到特征值 %s", charUUID)
	}
	s.mu.Lock()
	s.chars[su+"/"+cu] = chars[0]
	s.mu.Unlock()
	return chars[0], nil
}

func (s *nativeSession) Subscribe(_ context.Context, serviceUUID, charUUID string) error {
	ch, err := s.findChar(serviceUUID, charUUID)
	if err != nil {
		return err
	}
	su := strings.ToLower(strings.TrimSpace(serviceUUID))
	cu := strings.ToLower(strings.TrimSpace(charUUID))
	return ch.EnableNotifications(func(buf []byte) {
		s.emit(Event{
			Type:               "notify",
			Address:            s.address,
			ServiceUUID:        su,
			CharacteristicUUID: cu,
			DataBase64:         base64.StdEncoding.EncodeToString(buf),
		})
	})
}

func (s *nativeSession) Read(_ context.Context, serviceUUID, charUUID string, maxBytes int) ([]byte, error) {
	ch, err := s.findChar(serviceUUID, charUUID)
	if err != nil {
		return nil, err
	}
	if maxBytes <= 0 || maxBytes > 4096 {
		maxBytes = 512
	}
	buf := make([]byte, maxBytes)
	n, err := ch.Read(buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

func (s *nativeSession) Write(_ context.Context, serviceUUID, charUUID string, data []byte, withoutResponse bool) (int, error) {
	ch, err := s.findChar(serviceUUID, charUUID)
	if err != nil {
		return 0, err
	}
	if withoutResponse {
		return ch.WriteWithoutResponse(data)
	}
	return ch.Write(data)
}

func (s *nativeSession) Disconnect() error {
	s.parent.mu.Lock()
	delete(s.parent.active, s.key)
	s.parent.mu.Unlock()
	return s.device.Disconnect()
}
