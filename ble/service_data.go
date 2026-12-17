package ble

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// The callback's input buffer may be reused as soon as the callback returns.
func mergeServiceData(results map[string]map[string][]byte, address, uuid string, payload []byte) {
	address = strings.ToLower(address)
	if results[address] == nil {
		results[address] = make(map[string][]byte)
	}
	results[address][strings.ToLower(uuid)] = append([]byte{}, payload...)
}

// Service Data AD structures put the UUID in little-endian wire order.
// The payload that follows is opaque and must retain its original order.
func decodeServiceData(kind byte, data []byte) (string, []byte, bool) {
	const base = "-0000-1000-8000-00805f9b34fb"
	switch {
	case kind == 0x16 && len(data) >= 2:
		return fmt.Sprintf("%08x", binary.LittleEndian.Uint16(data)) + base, data[2:], true
	case kind == 0x20 && len(data) >= 4:
		return fmt.Sprintf("%08x", binary.LittleEndian.Uint32(data)) + base, data[4:], true
	case kind == 0x21 && len(data) >= 16:
		var id [16]byte
		for i := range id {
			id[i] = data[15-i]
		}
		return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]), data[16:], true
	default:
		return "", nil, false
	}
}
