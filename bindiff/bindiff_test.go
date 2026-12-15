package bindiff

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestDiffAndPatchRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	oldData := make([]byte, 512*1024)
	rng.Read(oldData)

	// Simulate an executable update: insert 4 KB near start (shifting everything),
	// modify several scattered 4-byte offsets, and append 2 KB at end.
	var newBuf bytes.Buffer
	newBuf.Write(oldData[:40000])
	inserted := make([]byte, 4096)
	rng.Read(inserted)
	newBuf.Write(inserted)
	tail := append([]byte(nil), oldData[40000:]...)
	for i := 1000; i < len(tail); i += 4096 {
		tail[i] ^= 0x3C
		tail[i+1] += 7
	}
	newBuf.Write(tail)
	suffix := make([]byte, 2048)
	rng.Read(suffix)
	newBuf.Write(suffix)
	newData := newBuf.Bytes()

	patch, err := Diff(oldData, newData)
	if err != nil {
		t.Fatalf("Diff failed: %v", err)
	}
	t.Logf("old=%d B, new=%d B, patch=%d B (%.1f%% of new)", len(oldData), len(newData), len(patch), 100.0*float64(len(patch))/float64(len(newData)))
	if len(patch) > len(newData)/5 {
		t.Fatalf("patch unexpectedly large: %d bytes for %d byte new file", len(patch), len(newData))
	}

	got, err := Patch(oldData, patch)
	if err != nil {
		t.Fatalf("Patch failed: %v", err)
	}
	if !bytes.Equal(got, newData) {
		t.Fatal("reconstructed binary does not match newData")
	}

	// Wrong base file must be rejected cleanly
	badOld := append([]byte(nil), oldData...)
	badOld[123] ^= 0xFF
	if _, err := Patch(badOld, patch); err == nil {
		t.Fatal("expected error when patching wrong base file")
	}

	// File-level helpers
	tmp := t.TempDir()
	oldFile := filepath.Join(tmp, "old.exe")
	newFile := filepath.Join(tmp, "new.exe")
	patchFile := filepath.Join(tmp, "delta.patch")
	outFile := filepath.Join(tmp, "reconstructed.exe")
	if err := os.WriteFile(oldFile, oldData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newFile, newData, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := DiffFile(oldFile, newFile, patchFile); err != nil {
		t.Fatalf("DiffFile failed: %v", err)
	}
	if err := PatchFile(oldFile, patchFile, outFile); err != nil {
		t.Fatalf("PatchFile failed: %v", err)
	}
}
