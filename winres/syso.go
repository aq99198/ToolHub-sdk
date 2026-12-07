package winres

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// VersionInfo describes the Windows PE VS_VERSION_INFO metadata (and optional .ico icon)
// embedded into an .exe via a generated COFF .syso resource object.
type VersionInfo struct {
	Version          string
	FileDescription  string
	ProductName      string
	InternalName     string
	OriginalFilename string
	CompanyName      string
	Comments         string
	IconICO          []byte // optional Windows .ico bytes embedded as RT_GROUP_ICON + RT_ICON
}

// WriteSysoAMD64 generates a standalone Windows x86_64 COFF .syso file containing
// RT_VERSION (and optional RT_GROUP_ICON/RT_ICON) in a .rsrc section so `go build`
// embeds metadata and app icon directly into the output .exe with zero external tools.
func WriteSysoAMD64(path string, info VersionInfo) error {
	data := BuildSysoAMD64(info)
	return os.WriteFile(path, data, 0o644)
}

type rsrcEntry struct {
	typeID   uint32
	nameID   uint32
	langID   uint32
	codePage uint32
	data     []byte
}

// BuildSysoAMD64 constructs the complete x86_64 COFF object bytes for .rsrc.
func BuildSysoAMD64(info VersionInfo) []byte {
	var entries []rsrcEntry
	if len(info.IconICO) > 0 {
		if grp, icons, err := parseICO(info.IconICO); err == nil && len(icons) > 0 {
			for i, img := range icons {
				entries = append(entries, rsrcEntry{
					typeID: 3, // RT_ICON
					nameID: uint32(i + 1),
					langID: 0x0409,
					data:   img,
				})
			}
			entries = append(entries, rsrcEntry{
				typeID: 14, // RT_GROUP_ICON
				nameID: 1,
				langID: 0x0409,
				data:   grp,
			})
		}
	}
	vsBlock := buildVSVersionInfo(info)
	entries = append(entries, rsrcEntry{
		typeID:   16, // RT_VERSION
		nameID:   1,
		langID:   0x0409,
		codePage: 1200,
		data:     vsBlock,
	})

	rsrc, relocOffsets := buildMultiRsrcSection(entries)

	const (
		coffHeaderSize    = 20
		sectionHeaderSize = 40
		relocEntrySize    = 10
		dataOffset        = coffHeaderSize + sectionHeaderSize
	)

	relocOffset := dataOffset + len(rsrc)
	symTableOffset := relocOffset + len(relocOffsets)*relocEntrySize

	var buf bytes.Buffer
	// 1. COFF File Header (20 bytes)
	_ = binary.Write(&buf, binary.LittleEndian, struct {
		Machine              uint16
		NumberOfSections     uint16
		TimeDateStamp        uint32
		PointerToSymbolTable uint32
		NumberOfSymbols      uint32
		SizeOfOptionalHeader uint16
		Characteristics      uint16
	}{
		Machine:              0x8664, // IMAGE_FILE_MACHINE_AMD64
		NumberOfSections:     1,
		TimeDateStamp:        0,
		PointerToSymbolTable: uint32(symTableOffset),
		NumberOfSymbols:      1,
		SizeOfOptionalHeader: 0,
		Characteristics:      0,
	})

	// 2. Section Header ".rsrc" (40 bytes)
	var secName [8]byte
	copy(secName[:], ".rsrc")
	_ = binary.Write(&buf, binary.LittleEndian, struct {
		Name                 [8]byte
		VirtualSize          uint32
		VirtualAddress       uint32
		SizeOfRawData        uint32
		PointerToRawData     uint32
		PointerToRelocations uint32
		PointerToLinenumbers uint32
		NumberOfRelocations  uint16
		NumberOfLinenumbers  uint16
		Characteristics      uint32
	}{
		Name:                 secName,
		SizeOfRawData:        uint32(len(rsrc)),
		PointerToRawData:     uint32(dataOffset),
		PointerToRelocations: uint32(relocOffset),
		NumberOfRelocations:  uint16(len(relocOffsets)),
		Characteristics:      0x40000040, // IMAGE_SCN_CNT_INITIALIZED_DATA | IMAGE_SCN_MEM_READ
	})

	// 3. .rsrc Raw Data
	buf.Write(rsrc)

	// 4. Relocations (10 bytes each): patch every IMAGE_RESOURCE_DATA_ENTRY.OffsetToData
	for _, rva := range relocOffsets {
		_ = binary.Write(&buf, binary.LittleEndian, struct {
			VirtualAddress   uint32
			SymbolTableIndex uint32
			Type             uint16
		}{
			VirtualAddress:   rva,
			SymbolTableIndex: 0, // symbol 0 (".rsrc")
			Type:             3, // IMAGE_REL_AMD64_ADDR32NB
		})
	}

	// 5. Symbol Table (18 bytes): static symbol ".rsrc" at section 1, offset 0
	_ = binary.Write(&buf, binary.LittleEndian, struct {
		Name               [8]byte
		Value              uint32
		SectionNumber      int16
		Type               uint16
		StorageClass       uint8
		NumberOfAuxSymbols uint8
	}{
		Name:          secName,
		Value:         0,
		SectionNumber: 1,
		Type:          0,
		StorageClass:  3, // IMAGE_SYM_CLASS_STATIC
	})

	// 6. COFF String Table (minimum 4 bytes holding length=4)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(4))

	return buf.Bytes()
}

// parseICO parses a standard Windows .ico file into a GRPICONDIR resource payload
// and individual RT_ICON image slices (supporting both PNG and BMP/DIB icon entries).
func parseICO(ico []byte) (grp []byte, icons [][]byte, err error) {
	if len(ico) < 6 {
		return nil, nil, fmt.Errorf("ico too short")
	}
	reserved := binary.LittleEndian.Uint16(ico[0:2])
	icoType := binary.LittleEndian.Uint16(ico[2:4])
	count := int(binary.LittleEndian.Uint16(ico[4:6]))
	if reserved != 0 || icoType != 1 || count <= 0 {
		return nil, nil, fmt.Errorf("invalid ico header")
	}
	if len(ico) < 6+count*16 {
		return nil, nil, fmt.Errorf("ico directory truncated")
	}

	var grpBuf bytes.Buffer
	_ = binary.Write(&grpBuf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&grpBuf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&grpBuf, binary.LittleEndian, uint16(count))

	icons = make([][]byte, 0, count)
	for i := 0; i < count; i++ {
		off := 6 + i*16
		size := binary.LittleEndian.Uint32(ico[off+8 : off+12])
		imgOff := binary.LittleEndian.Uint32(ico[off+12 : off+16])
		if uint64(imgOff)+uint64(size) > uint64(len(ico)) || size == 0 {
			return nil, nil, fmt.Errorf("ico entry %d out of bounds", i)
		}
		// GRPICONDIRENTRY is the first 12 bytes of ICONDIRENTRY + uint16 resource ID.
		grpBuf.Write(ico[off : off+12])
		_ = binary.Write(&grpBuf, binary.LittleEndian, uint16(i+1))

		imgCopy := make([]byte, size)
		copy(imgCopy, ico[imgOff:imgOff+size])
		icons = append(icons, imgCopy)
	}
	return grpBuf.Bytes(), icons, nil
}

func buildMultiRsrcSection(entries []rsrcEntry) ([]byte, []uint32) {
	// Sort entries strictly by (typeID, nameID, langID) as required by PE/COFF spec.
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].typeID != entries[j].typeID {
			return entries[i].typeID < entries[j].typeID
		}
		if entries[i].nameID != entries[j].nameID {
			return entries[i].nameID < entries[j].nameID
		}
		return entries[i].langID < entries[j].langID
	})

	type langGroup struct {
		entry rsrcEntry
	}
	type nameGroup struct {
		nameID uint32
		langs  []langGroup
	}
	type typeGroup struct {
		typeID uint32
		names  []nameGroup
	}

	var types []typeGroup
	for _, e := range entries {
		if len(types) == 0 || types[len(types)-1].typeID != e.typeID {
			types = append(types, typeGroup{typeID: e.typeID})
		}
		tg := &types[len(types)-1]
		if len(tg.names) == 0 || tg.names[len(tg.names)-1].nameID != e.nameID {
			tg.names = append(tg.names, nameGroup{nameID: e.nameID})
		}
		ng := &tg.names[len(tg.names)-1]
		ng.langs = append(ng.langs, langGroup{entry: e})
	}

	const (
		dirHdrSize   = 16
		dirEntrySize = 8
		dataDescSize = 16
		dirBit       = 0x80000000
	)

	// Layout calculation:
	// [Level 1 dir]
	// [Level 2 dirs for each type]
	// [Level 3 dirs for each (type, name)]
	// [IMAGE_RESOURCE_DATA_ENTRY for each leaf]
	// [4-byte aligned raw payloads]
	offset := dirHdrSize + len(types)*dirEntrySize

	level2Offsets := make([]uint32, len(types))
	for ti, tg := range types {
		level2Offsets[ti] = uint32(offset)
		offset += dirHdrSize + len(tg.names)*dirEntrySize
	}

	level3Offsets := make([][]uint32, len(types))
	for ti, tg := range types {
		level3Offsets[ti] = make([]uint32, len(tg.names))
		for ni, ng := range tg.names {
			level3Offsets[ti][ni] = uint32(offset)
			offset += dirHdrSize + len(ng.langs)*dirEntrySize
		}
	}

	dataDescBase := uint32(offset)
	leafCount := len(entries)
	offset += leafCount * dataDescSize

	payloadOffsets := make([]uint32, leafCount)
	for i, e := range entries {
		for offset%4 != 0 {
			offset++
		}
		payloadOffsets[i] = uint32(offset)
		offset += len(e.data)
	}

	var buf bytes.Buffer
	writeDirHdr := func(numID int) {
		_ = binary.Write(&buf, binary.LittleEndian, struct {
			Characteristics      uint32
			TimeDateStamp        uint32
			MajorVersion         uint16
			MinorVersion         uint16
			NumberOfNamedEntries uint16
			NumberOfIdEntries    uint16
		}{NumberOfIdEntries: uint16(numID)})
	}
	writeDirItem := func(id uint32, off uint32) {
		_ = binary.Write(&buf, binary.LittleEndian, struct {
			NameOrID     uint32
			OffsetToData uint32
		}{NameOrID: id, OffsetToData: off})
	}

	// Level 1 directory
	writeDirHdr(len(types))
	for ti, tg := range types {
		writeDirItem(tg.typeID, dirBit|level2Offsets[ti])
	}

	// Level 2 directories
	for ti, tg := range types {
		writeDirHdr(len(tg.names))
		for ni, ng := range tg.names {
			writeDirItem(ng.nameID, dirBit|level3Offsets[ti][ni])
		}
	}

	// Level 3 directories
	leafIdx := 0
	for _, tg := range types {
		for _, ng := range tg.names {
			writeDirHdr(len(ng.langs))
			for _, lg := range ng.langs {
				descOff := dataDescBase + uint32(leafIdx*dataDescSize)
				writeDirItem(lg.entry.langID, descOff)
				leafIdx++
			}
		}
	}

	// IMAGE_RESOURCE_DATA_ENTRY table + collect relocation RVAs
	relocs := make([]uint32, 0, leafCount)
	for i, e := range entries {
		relocs = append(relocs, uint32(buf.Len()))
		_ = binary.Write(&buf, binary.LittleEndian, struct {
			OffsetToData uint32
			Size         uint32
			CodePage     uint32
			Reserved     uint32
		}{
			OffsetToData: payloadOffsets[i],
			Size:         uint32(len(e.data)),
			CodePage:     e.codePage,
		})
	}

	// Payloads (4-byte aligned)
	for _, e := range entries {
		pad4(&buf)
		buf.Write(e.data)
	}
	pad4(&buf)
	return buf.Bytes(), relocs
}

func buildVSVersionInfo(info VersionInfo) []byte {
	v0, v1, v2, v3 := parseQuadVersion(info.Version)
	verMS := (uint32(v0) << 16) | uint32(v1)
	verLS := (uint32(v2) << 16) | uint32(v3)
	displayVer := strings.TrimSpace(info.Version)
	if displayVer == "" {
		displayVer = "0.1.0"
	}

	// VS_FIXEDFILEINFO (52 bytes)
	var fixed bytes.Buffer
	_ = binary.Write(&fixed, binary.LittleEndian, struct {
		Signature        uint32
		StrucVersion     uint32
		FileVersionMS    uint32
		FileVersionLS    uint32
		ProductVersionMS uint32
		ProductVersionLS uint32
		FileFlagsMask    uint32
		FileFlags        uint32
		FileOS           uint32
		FileType         uint32
		FileSubtype      uint32
		FileDateMS       uint32
		FileDateLS       uint32
	}{
		Signature:        0xFEEF04BD,
		StrucVersion:     0x00010000,
		FileVersionMS:    verMS,
		FileVersionLS:    verLS,
		ProductVersionMS: verMS,
		ProductVersionLS: verLS,
		FileFlagsMask:    0x0000003F,
		FileFlags:        0,
		FileOS:           0x00040004, // VOS_NT_WINDOWS32
		FileType:         0x00000001, // VFT_APP
	})

	// StringTable entries (Lang 0409, CodePage 04B0 = 1200 UTF-16LE)
	pairs := [][2]string{
		{"CompanyName", fallback(info.CompanyName, "ToolHub")},
		{"FileDescription", fallback(info.FileDescription, info.ProductName)},
		{"FileVersion", displayVer},
		{"InternalName", info.InternalName},
		{"OriginalFilename", info.OriginalFilename},
		{"ProductName", fallback(info.ProductName, info.FileDescription)},
		{"ProductVersion", displayVer},
		{"Comments", info.Comments},
	}
	var stringNodes [][]byte
	for _, kv := range pairs {
		if kv[1] == "" {
			continue
		}
		stringNodes = append(stringNodes, buildStringNode(kv[0], kv[1]))
	}
	stringTable := buildNode("040904B0", 1, nil, stringNodes...)
	stringFileInfo := buildNode("StringFileInfo", 1, nil, stringTable)

	// VarFileInfo -> Translation (0x0409, 0x04B0)
	var trans bytes.Buffer
	_ = binary.Write(&trans, binary.LittleEndian, uint16(0x0409))
	_ = binary.Write(&trans, binary.LittleEndian, uint16(0x04B0))
	varNode := buildNode("Translation", 0, trans.Bytes())
	varFileInfo := buildNode("VarFileInfo", 1, nil, varNode)

	return buildNode("VS_VERSION_INFO", 0, fixed.Bytes(), stringFileInfo, varFileInfo)
}

func buildStringNode(key, value string) []byte {
	valUnits := utf16.Encode([]rune(value + "\x00"))
	var valBuf bytes.Buffer
	for _, u := range valUnits {
		_ = binary.Write(&valBuf, binary.LittleEndian, u)
	}
	// For String nodes, wValueLength is the length in UTF-16 WORDs (including NUL).
	return buildRawNode(key, 1, uint16(len(valUnits)), valBuf.Bytes())
}

func buildNode(key string, wType uint16, value []byte, children ...[]byte) []byte {
	return buildRawNode(key, wType, uint16(len(value)), value, children...)
}

func buildRawNode(key string, wType uint16, wValueLength uint16, value []byte, children ...[]byte) []byte {
	var buf bytes.Buffer
	// Reserve wLength (2), wValueLength (2), wType (2)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, wValueLength)
	_ = binary.Write(&buf, binary.LittleEndian, wType)

	// szKey (UTF-16LE NUL-terminated)
	for _, u := range utf16.Encode([]rune(key + "\x00")) {
		_ = binary.Write(&buf, binary.LittleEndian, u)
	}
	if len(value) > 0 {
		pad4(&buf)
		buf.Write(value)
	}
	for _, child := range children {
		pad4(&buf)
		buf.Write(child)
	}

	raw := buf.Bytes()
	binary.LittleEndian.PutUint16(raw[0:2], uint16(len(raw)))
	return raw
}

func pad4(buf *bytes.Buffer) {
	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
}

func parseQuadVersion(ver string) (uint16, uint16, uint16, uint16) {
	s := strings.TrimSpace(ver)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	// Strip prerelease/build metadata (e.g. "1.0.1-rc1" -> "1.0.1")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	var nums [4]uint16
	for i := 0; i < len(parts) && i < 4; i++ {
		n, err := strconv.Atoi(parts[i])
		if err == nil && n >= 0 && n <= 65535 {
			nums[i] = uint16(n)
		}
	}
	return nums[0], nums[1], nums[2], nums[3]
}

func fallback(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
