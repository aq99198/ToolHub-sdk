package ble

import (
	"bytes"
	"testing"
)

func TestDecodeServiceData(t *testing.T) {
	for _, tc := range []struct {
		kind byte
		wire []byte
		uuid string
	}{
		{0x16, []byte{0x0f, 0x18}, "0000180f-0000-1000-8000-00805f9b34fb"},
		{0x20, []byte{0x78, 0x56, 0x34, 0x12}, "12345678-0000-1000-8000-00805f9b34fb"},
		{0x21, []byte{0xff, 0xee, 0xdd, 0xcc, 0xbb, 0xaa, 0x99, 0x88, 0x77, 0x66, 0x55, 0x44, 0x33, 0x22, 0x11, 0x00}, "00112233-4455-6677-8899-aabbccddeeff"},
	} {
		for i := range tc.wire {
			if _, _, ok := decodeServiceData(tc.kind, tc.wire[:i]); ok {
				t.Fatalf("accepted short UUID %x/%d", tc.kind, i)
			}
		}
		for _, payload := range [][]byte{{}, {0, 0xf0, 0x37, 0xff}} {
			id, data, ok := decodeServiceData(tc.kind, append(tc.wire, payload...))
			if !ok || id != tc.uuid || !bytes.Equal(data, payload) {
				t.Fatalf("%x: %q %x", tc.kind, id, data)
			}
		}
	}
	if _, _, ok := decodeServiceData(0xff, make([]byte, 20)); ok {
		t.Fatal("manufacturer data treated as service data")
	}
}

func TestServiceDataMerge(t *testing.T) {
	records := make(map[string]map[string][]byte)
	input := []byte{0xaa, 0x00}
	mergeServiceData(records, "AA", "FOO", input)
	input[0] = 0
	mergeServiceData(records, "aa", "bar", input)
	mergeServiceData(records, "BB", "foo", []byte{1})
	if !bytes.Equal(records["aa"]["foo"], []byte{0xaa, 0}) || len(records["aa"]) != 2 || len(records) != 2 {
		t.Fatal(records)
	}
	mergeServiceData(records, "Aa", "Foo", nil)
	if p := records["aa"]["foo"]; p == nil || len(p) != 0 {
		t.Fatalf("empty payload lost: %#v", records)
	}
}
