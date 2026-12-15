package bindiff

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// Magic header for ToolHub binary delta patch format ("THDIFF01").
// Format:
//   [8 bytes]  Magic "THDIFF01"
//   [8 bytes]  uint64 oldSize
//   [8 bytes]  uint64 newSize
//   [32 bytes] oldSHA256
//   [32 bytes] newSHA256
//   [8 bytes]  uint64 ctrlGzipLen
//   [8 bytes]  uint64 diffGzipLen
//   [8 bytes]  uint64 extraGzipLen
//   [ctrlGzipLen bytes]  gzip-compressed sequence of (diffLen int64, extraLen int64, seek int64) varints
//   [diffGzipLen bytes]  gzip-compressed bytewise (new[i] - old[j]) delta stream
//   [extraGzipLen bytes] gzip-compressed literal insertion stream
var patchMagic = [8]byte{'T', 'H', 'D', 'I', 'F', 'F', '0', '1'}

const (
	anchorLen   = 16
	indexStride = 4
	hashBits    = 22 // 4M buckets -> 16 MB table, fast & low-collision for 24-64MB executables
	hashMask    = (1 << hashBits) - 1
	maxChain    = 6 // probe a few neighboring slots on collision
)

// DiffFile computes a compact binary delta patch from oldPath to newPath and writes it to patchPath.
func DiffFile(oldPath, newPath, patchPath string) (int64, error) {
	oldData, err := os.ReadFile(oldPath)
	if err != nil {
		return 0, fmt.Errorf("读取旧版本文件失败: %w", err)
	}
	newData, err := os.ReadFile(newPath)
	if err != nil {
		return 0, fmt.Errorf("读取新版本文件失败: %w", err)
	}
	patchBytes, err := Diff(oldData, newData)
	if err != nil {
		return 0, err
	}
	if err := os.WriteFile(patchPath, patchBytes, 0o644); err != nil {
		return 0, fmt.Errorf("写入差分补丁失败: %w", err)
	}
	return int64(len(patchBytes)), nil
}

// PatchFile applies patchPath to oldPath and writes the reconstructed new binary to outPath,
// verifying both oldSHA256 and newSHA256 recorded inside the patch header.
func PatchFile(oldPath, patchPath, outPath string) error {
	oldData, err := os.ReadFile(oldPath)
	if err != nil {
		return fmt.Errorf("读取当前程序失败: %w", err)
	}
	patchData, err := os.ReadFile(patchPath)
	if err != nil {
		return fmt.Errorf("读取补丁文件失败: %w", err)
	}
	newData, err := Patch(oldData, patchData)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return fmt.Errorf("创建目标文件失败: %w", err)
	}
	if _, err := out.Write(newData); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Diff generates a bsdiff-style binary patch (ctrl + byte-subtraction diff + extra, each gzip-compressed)
// using an O(N) anchor hash table + bsdiff fuzzy bidirectional extension.
func Diff(oldData, newData []byte) ([]byte, error) {
	oldLen := len(oldData)
	newLen := len(newData)

	// Build open-addressed hash table of anchorLen-byte windows in oldData (stored as offset+1; 0 = empty).
	table := make([]uint32, 1<<hashBits)
	if oldLen >= anchorLen {
		limit := oldLen - anchorLen
		for pos := 0; pos <= limit; pos += indexStride {
			h := hash16(oldData[pos : pos+anchorLen])
			for probe := 0; probe < maxChain; probe++ {
				slot := (h + uint32(probe)) & hashMask
				if table[slot] == 0 {
					table[slot] = uint32(pos + 1)
					break
				}
			}
		}
	}

	var ctrlBuf, diffBuf, extraBuf bytes.Buffer
	var varintTmp [binary.MaxVarintLen64]byte
	writeVarint := func(v int64) {
		n := binary.PutVarint(varintTmp[:], v)
		ctrlBuf.Write(varintTmp[:n])
	}

	lastScan := 0
	lastPos := 0
	lastOffset := 0

	scan := 0
	pos := 0
	matchLen := 0

	for scan < newLen || lastScan < newLen {
		oldScore := 0
		scsc := scan
		found := false

		for scan < newLen {
			// Fast path: if current position is already aligned with lastOffset and matches
			// an anchor, skip the whole identical aligned run in O(runLen) instead of byte-by-byte.
			if scan+anchorLen <= newLen && oldLen >= anchorLen {
				if pred := scan + lastOffset; pred >= 0 && pred+anchorLen <= oldLen &&
					bytes.Equal(oldData[pred:pred+anchorLen], newData[scan:scan+anchorLen]) {
					run := matchForward(oldData, newData, pred, scan)
					scan += run
					scsc = scan
					oldScore = 0
					continue
				}
			}

			// Otherwise probe hash table for a shifted/relocated anchor match.
			if scan+anchorLen <= newLen && oldLen >= anchorLen {
				bestPos, bestLen := findShiftedAnchor(oldData, newData, table, scan)
				if bestLen >= anchorLen {
					pos = bestPos
					matchLen = bestLen
					for scsc < scan+matchLen {
						if scsc+lastOffset >= 0 && scsc+lastOffset < oldLen &&
							oldData[scsc+lastOffset] == newData[scsc] {
							oldScore++
						}
						scsc++
					}
					if matchLen-oldScore >= 8 {
						found = true
						break
					}
				}
			}

			if scan+lastOffset >= 0 && scan+lastOffset < oldLen &&
				oldData[scan+lastOffset] == newData[scan] {
				oldScore--
			}
			scan++
			if scsc < scan {
				scsc = scan
				oldScore = 0
			}
		}

		if !found {
			pos = oldLen
			matchLen = 0
		}

		// Extend last match forward (lenf) using bsdiff's >50% fuzzy matching rule.
		lenf := 0
		{
			s, sf, best := 0, 0, 0
			for i := 0; lastScan+i < scan && lastPos+i < oldLen; i++ {
				if oldData[lastPos+i] == newData[lastScan+i] {
					s++
				}
				if s*2-(i+1) > sf*2-best {
					sf = s
					best = i + 1
				}
			}
			lenf = best
		}

		// Extend new match backward (lenb) using bsdiff's >50% fuzzy matching rule.
		lenb := 0
		if scan < newLen {
			s, sb, best := 0, 0, 0
			for i := 1; scan >= lastScan+i && pos >= i; i++ {
				if oldData[pos-i] == newData[scan-i] {
					s++
				}
				if s*2-i > sb*2-best {
					sb = s
					best = i
				}
			}
			lenb = best
		}

		// Resolve overlap between forward extension of previous match and backward extension of new match.
		if lastScan+lenf > scan-lenb {
			overlap := (lastScan + lenf) - (scan - lenb)
			s, ss, lens := 0, 0, 0
			for i := 0; i < overlap; i++ {
				if newData[lastScan+lenf-overlap+i] == oldData[lastPos+lenf-overlap+i] {
					s++
				}
				if newData[scan-lenb+i] == oldData[pos-lenb+i] {
					s--
				}
				if s > ss {
					ss = s
					lens = i + 1
				}
			}
			lenf += lens - overlap
			lenb -= lens
		}

		// Emit diff bytes for [lastScan, lastScan+lenf)
		for i := 0; i < lenf; i++ {
			diffBuf.WriteByte(newData[lastScan+i] - oldData[lastPos+i])
		}
		// Emit extra literal bytes for [lastScan+lenf, scan-lenb)
		extraLen := (scan - lenb) - (lastScan + lenf)
		if extraLen > 0 {
			extraBuf.Write(newData[lastScan+lenf : scan-lenb])
		}

		seek := (pos - lenb) - (lastPos + lenf)
		writeVarint(int64(lenf))
		writeVarint(int64(extraLen))
		writeVarint(int64(seek))

		lastScan = scan - lenb
		lastPos = pos - lenb
		lastOffset = pos - scan

		if scan < newLen {
			scan += matchLen
			matchLen = 0
		}
	}

	ctrlGz, err := gzipCompress(ctrlBuf.Bytes())
	if err != nil {
		return nil, err
	}
	diffGz, err := gzipCompress(diffBuf.Bytes())
	if err != nil {
		return nil, err
	}
	extraGz, err := gzipCompress(extraBuf.Bytes())
	if err != nil {
		return nil, err
	}

	oldSum := sha256.Sum256(oldData)
	newSum := sha256.Sum256(newData)

	var out bytes.Buffer
	out.Grow(8 + 8 + 8 + 32 + 32 + 24 + len(ctrlGz) + len(diffGz) + len(extraGz))
	out.Write(patchMagic[:])
	_ = binary.Write(&out, binary.LittleEndian, uint64(oldLen))
	_ = binary.Write(&out, binary.LittleEndian, uint64(newLen))
	out.Write(oldSum[:])
	out.Write(newSum[:])
	_ = binary.Write(&out, binary.LittleEndian, uint64(len(ctrlGz)))
	_ = binary.Write(&out, binary.LittleEndian, uint64(len(diffGz)))
	_ = binary.Write(&out, binary.LittleEndian, uint64(len(extraGz)))
	out.Write(ctrlGz)
	out.Write(diffGz)
	out.Write(extraGz)
	return out.Bytes(), nil
}

// Patch reconstructs newData from oldData + patchData and verifies both SHA-256 digests.
func Patch(oldData, patchData []byte) ([]byte, error) {
	const headerSize = 8 + 8 + 8 + 32 + 32 + 24
	if len(patchData) < headerSize {
		return nil, errors.New("差分补丁文件头不完整")
	}
	if !bytes.Equal(patchData[:8], patchMagic[:]) {
		return nil, errors.New("不支持的差分补丁格式")
	}

	oldSize := binary.LittleEndian.Uint64(patchData[8:16])
	newSize := binary.LittleEndian.Uint64(patchData[16:24])
	if uint64(len(oldData)) != oldSize {
		return nil, fmt.Errorf("基准文件大小不匹配（期望 %d，实际 %d）", oldSize, len(oldData))
	}
	expectedOldSHA := patchData[24:56]
	expectedNewSHA := patchData[56:88]
	actualOldSHA := sha256.Sum256(oldData)
	if !bytes.Equal(actualOldSHA[:], expectedOldSHA) {
		return nil, errors.New("基准文件 SHA-256 不匹配，无法应用差分补丁")
	}

	ctrlLen := binary.LittleEndian.Uint64(patchData[88:96])
	diffLen := binary.LittleEndian.Uint64(patchData[96:104])
	extraLen := binary.LittleEndian.Uint64(patchData[104:112])

	totalPayload := uint64(headerSize) + ctrlLen + diffLen + extraLen
	if totalPayload != uint64(len(patchData)) {
		return nil, errors.New("差分补丁数据长度异常")
	}
	if newSize > 512<<20 {
		return nil, errors.New("差分目标文件大小超出安全上限")
	}

	off := uint64(headerSize)
	ctrlRaw, err := gzipDecompress(patchData[off : off+ctrlLen])
	if err != nil {
		return nil, fmt.Errorf("解压补丁控制流失败: %w", err)
	}
	off += ctrlLen
	diffRaw, err := gzipDecompress(patchData[off : off+diffLen])
	if err != nil {
		return nil, fmt.Errorf("解压补丁差分流失败: %w", err)
	}
	off += diffLen
	extraRaw, err := gzipDecompress(patchData[off : off+extraLen])
	if err != nil {
		return nil, fmt.Errorf("解压补丁增量流失败: %w", err)
	}

	ctrlReader := bytes.NewReader(ctrlRaw)
	diffPos := 0
	extraPos := 0

	newData := make([]byte, newSize)
	oldPos := int64(0)
	newPos := int64(0)

	for newPos < int64(newSize) {
		dLen, err := binary.ReadVarint(ctrlReader)
		if err != nil {
			return nil, fmt.Errorf("读取补丁控制项失败: %w", err)
		}
		eLen, err := binary.ReadVarint(ctrlReader)
		if err != nil {
			return nil, fmt.Errorf("读取补丁控制项失败: %w", err)
		}
		seek, err := binary.ReadVarint(ctrlReader)
		if err != nil {
			return nil, fmt.Errorf("读取补丁控制项失败: %w", err)
		}
		if dLen < 0 || eLen < 0 || newPos+dLen+eLen > int64(newSize) {
			return nil, errors.New("补丁控制项越界")
		}
		if diffPos+int(dLen) > len(diffRaw) || extraPos+int(eLen) > len(extraRaw) {
			return nil, errors.New("补丁数据流提前结束")
		}
		for i := int64(0); i < dLen; i++ {
			b := diffRaw[diffPos+int(i)]
			if oldPos+i >= 0 && oldPos+i < int64(len(oldData)) {
				b += oldData[oldPos+i]
			}
			newData[newPos+i] = b
		}
		diffPos += int(dLen)
		newPos += dLen
		oldPos += dLen

		copy(newData[newPos:newPos+eLen], extraRaw[extraPos:extraPos+int(eLen)])
		extraPos += int(eLen)
		newPos += eLen
		oldPos += seek
	}

	actualNewSHA := sha256.Sum256(newData)
	if !bytes.Equal(actualNewSHA[:], expectedNewSHA) {
		return nil, errors.New("合成后的新版本 SHA-256 校验失败")
	}
	return newData, nil
}

func findShiftedAnchor(oldData, newData []byte, table []uint32, scan int) (bestPos, bestLen int) {
	h := hash16(newData[scan : scan+anchorLen])
	for probe := 0; probe < maxChain; probe++ {
		entry := table[(h+uint32(probe))&hashMask]
		if entry == 0 {
			break
		}
		cand := int(entry - 1)
		if cand+anchorLen > len(oldData) {
			continue
		}
		if !bytes.Equal(oldData[cand:cand+anchorLen], newData[scan:scan+anchorLen]) {
			continue
		}
		n := matchForward(oldData, newData, cand, scan)
		if n > bestLen {
			bestLen = n
			bestPos = cand
			if bestLen >= 256 {
				break
			}
		}
	}
	return bestPos, bestLen
}

func matchForward(oldData, newData []byte, oldPos, newPos int) int {
	maxLen := len(oldData) - oldPos
	if rem := len(newData) - newPos; rem < maxLen {
		maxLen = rem
	}
	n := anchorLen
	for n+8 <= maxLen &&
		binary.LittleEndian.Uint64(oldData[oldPos+n:]) == binary.LittleEndian.Uint64(newData[newPos+n:]) {
		n += 8
	}
	for n < maxLen && oldData[oldPos+n] == newData[newPos+n] {
		n++
	}
	return n
}

func hash16(b []byte) uint32 {
	a := binary.LittleEndian.Uint64(b[0:8])
	c := binary.LittleEndian.Uint64(b[8:16])
	x := (a*0x9e3779b97f4a7c15 ^ c*0xbf58476d1ce4e5b9)
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	return uint32(x>>32) & hashMask
}

func gzipCompress(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	gw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := gw.Write(data); err != nil {
		gw.Close()
		return nil, err
	}
	if err := gw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func gzipDecompress(data []byte) ([]byte, error) {
	gr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer gr.Close()
	return io.ReadAll(gr)
}
