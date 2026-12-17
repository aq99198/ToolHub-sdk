package blebridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestScanServiceData(t *testing.T) {
	const id = "0000180f-0000-1000-8000-00805f9b34fb"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/ble-bridge/scan" {
			http.Error(w, "unexpected request", 400)
			return
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req["include_service_data"] != true || req["duration_ms"] != float64(1000) {
			t.Errorf("bad extended scan: %v, %v", req, err)
		}
		io.WriteString(w, `{"devices":[{"address":"A","service_data":{"0000180f-0000-1000-8000-00805f9b34fb":"AP8B","other":""},"manufacturer_data":{"0x1234":"BA==" }},{"address":"B","service_data":{}},{"address":"C"}]}`)
	}))
	defer s.Close()
	c := Client{BaseURL: s.URL, HTTP: s.Client()}
	devices, err := c.ScanWithServiceData(context.Background(), time.Second)
	if err != nil || len(devices) != 3 {
		t.Fatal(devices, err)
	}
	d := devices[0]
	if !bytes.Equal(d.ServiceData[id], []byte{0, 255, 1}) || d.ServiceData["other"] == nil || d.ManufacturerData["0x1234"] != "BA==" {
		t.Fatal(d)
	}
	if devices[1].ServiceData == nil || devices[2].ServiceData != nil {
		t.Fatal("empty and omitted service_data conflated")
	}
}

func TestPlainScanKeepsWireFormat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req) != 1 || req["duration_ms"] != float64(4000) {
			t.Errorf("unexpected plain scan fields: %v, %v", req, err)
		}
		io.WriteString(w, `{"devices":[{"address":"A","name":"sensor","rssi":-40,"service_data":{"other":"invalid base64"}}]}`)
	}))
	defer server.Close()
	c := Client{BaseURL: server.URL, HTTP: server.Client()}
	devices, err := c.Scan(context.Background(), 0)
	if err != nil || len(devices) != 1 || devices[0].RSSI != -40 {
		t.Fatal(devices, err)
	}
	raw, err := json.Marshal(devices)
	if err != nil || bytes.Contains(raw, []byte("service_data")) {
		t.Fatal(string(raw), err)
	}
}
