package ble

import (
	"context"
	"encoding/base64"
	"time"
)

// Device describes a discovered Bluetooth Low Energy peripheral.
type Device struct {
	Address          string            `json:"address"`
	Name             string            `json:"name"`
	RSSI             int16             `json:"rssi"`
	ServiceUUIDs     []string          `json:"service_uuids,omitempty"`
	ManufacturerData map[string]string `json:"manufacturer_data,omitempty"`
}

// DeviceWithServiceData extends a scan result without changing Device or its JSON.
type DeviceWithServiceData struct {
	Device
	// ServiceData maps lowercase, full service UUIDs to the advertised payload
	// without the UUID. An empty map means no data, nil means an older bridge.
	ServiceData map[string][]byte `json:"service_data"`
}

// Service describes a discovered GATT service and its characteristic UUIDs.
type Service struct {
	UUID            string   `json:"uuid"`
	Characteristics []string `json:"characteristics"`
}

// Event represents an asynchronous BLE notification or disconnect event.
type Event struct {
	Type               string `json:"type"` // "notify" | "disconnected"
	Address            string `json:"address,omitempty"`
	ServiceUUID        string `json:"service_uuid,omitempty"`
	CharacteristicUUID string `json:"characteristic_uuid,omitempty"`
	DataBase64         string `json:"data_base64,omitempty"`
}

// Data decodes DataBase64 into raw bytes.
func (e Event) Data() []byte {
	if e.DataBase64 == "" {
		return nil
	}
	b, _ := base64.StdEncoding.DecodeString(e.DataBase64)
	return b
}

// Session represents an active BLE connection.
type Session interface {
	Address() string
	Name() string
	Discover(ctx context.Context, serviceUUIDs []string) ([]Service, error)
	Subscribe(ctx context.Context, serviceUUID, charUUID string) error
	Read(ctx context.Context, serviceUUID, charUUID string, maxBytes int) ([]byte, error)
	Write(ctx context.Context, serviceUUID, charUUID string, data []byte, withoutResponse bool) (int, error)
	Events() <-chan Event
	Disconnect() error
}

// Client is the unified, zero-CGO cross-platform BLE interface for ToolHub applets.
// On Windows/Linux it talks directly to OS Bluetooth (WinRT/BlueZ);
// on macOS it transparently routes through ToolHub's built-in CoreBluetooth bridge.
type Client interface {
	Scan(ctx context.Context, duration time.Duration) ([]Device, error)
	Connect(ctx context.Context, address string) (Session, error)
}

// TimeoutConnector is an optional capability of Windows clients. The timeout
// applies to this connection's link wait only. WinRT cannot interrupt that wait,
// so cancellation closes a late connection before returning the context error.
type TimeoutConnector interface {
	ConnectWithTimeout(ctx context.Context, address string, timeout time.Duration) (Session, error)
}

// NewClient returns the unified cross-platform BLE client for the current OS.
func NewClient() (Client, error) {
	return newPlatformClient()
}

// ServiceDataClient opts into reading service data on a per-scan basis.
// Scan and Connect retain the same behavior as on Client.
type ServiceDataClient interface {
	Client
	ScanWithServiceData(ctx context.Context, duration time.Duration) ([]DeviceWithServiceData, error)
}

// NewServiceDataClient provides ScanWithServiceData without extending Client.
func NewServiceDataClient() (ServiceDataClient, error) {
	return newPlatformClient()
}
