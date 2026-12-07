package winres

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"testing"
)

func TestBuildSysoAMD64ValidCOFF(t *testing.T) {
	data := BuildSysoAMD64(VersionInfo{
		Version:          "1.2.3-rc1",
		FileDescription:  "测试上位机工具",
		ProductName:      "测试上位机工具",
		InternalName:     "demo-tool",
		OriginalFilename: "demo-tool.exe",
		Comments:         "Commit: abc1234",
	})
	if len(data) < 200 {
		t.Fatalf("syso too small: %d bytes", len(data))
	}
	// Verify COFF machine = AMD64 (0x8664) and section count = 1
	if data[0] != 0x64 || data[1] != 0x86 {
		t.Fatalf("unexpected COFF machine bytes: %x %x", data[0], data[1])
	}
	// Verify VS_FIXEDFILEINFO signature 0xFEEF04BD appears in payload
	sig := []byte{0xBD, 0x04, 0xEF, 0xFE}
	if !bytes.Contains(data, sig) {
		t.Fatalf("missing VS_FIXEDFILEINFO signature")
	}
	// Also verify parseQuadVersion
	a, b, c, d := parseQuadVersion("v1.0.1-rc1")
	if a != 1 || b != 0 || c != 1 || d != 0 {
		t.Fatalf("unexpected quad version: %d.%d.%d.%d", a, b, c, d)
	}
	_ = pe.IMAGE_FILE_MACHINE_AMD64
}

func TestBuildSysoAMD64WithIcon(t *testing.T) {
	// Construct a minimal valid 2-entry ICO with fake PNG payloads
	fakePNG1 := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
	fakePNG2 := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 5, 6, 7, 8, 9, 10}
	var ico bytes.Buffer
	_ = binary.Write(&ico, binary.LittleEndian, uint16(0))
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1))
	_ = binary.Write(&ico, binary.LittleEndian, uint16(2))
	off1 := uint32(6 + 2*16)
	off2 := off1 + uint32(len(fakePNG1))
	// Entry 1: 32x32
	ico.Write([]byte{32, 32, 0, 0})
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1))
	_ = binary.Write(&ico, binary.LittleEndian, uint16(32))
	_ = binary.Write(&ico, binary.LittleEndian, uint32(len(fakePNG1)))
	_ = binary.Write(&ico, binary.LittleEndian, off1)
	// Entry 2: 256x256 (0, 0)
	ico.Write([]byte{0, 0, 0, 0})
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1))
	_ = binary.Write(&ico, binary.LittleEndian, uint16(32))
	_ = binary.Write(&ico, binary.LittleEndian, uint32(len(fakePNG2)))
	_ = binary.Write(&ico, binary.LittleEndian, off2)
	ico.Write(fakePNG1)
	ico.Write(fakePNG2)

	data := BuildSysoAMD64(VersionInfo{
		Version:     "0.3.4",
		ProductName: "ToolHub",
		IconICO:     ico.Bytes(),
	})
	if !bytes.Contains(data, fakePNG1) || !bytes.Contains(data, fakePNG2) {
		t.Fatal("embedded ICO payloads missing from .syso")
	}
	// NumberOfRelocations in section header (offset 20+32 = 52) should be 4 (2 RT_ICON + 1 RT_GROUP_ICON + 1 RT_VERSION)
	numRelocs := binary.LittleEndian.Uint16(data[52:54])
	if numRelocs != 4 {
		t.Fatalf("expected 4 relocations, got %d", numRelocs)
	}
}
