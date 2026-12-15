package bindiff

import (
	"archive/zip"
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func makeTestZip(t *testing.T, dst string, files map[string]struct {
	data []byte
	mode os.FileMode
}) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, spec := range files {
		hdr := &zip.FileHeader{
			Name:   name,
			Method: zip.Deflate,
		}
		if spec.mode != 0 {
			hdr.SetMode(spec.mode)
		} else {
			hdr.SetMode(0o644)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(spec.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func extractTestZip(t *testing.T, zipPath, dstDir string) {
	t.Helper()
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, f := range r.File {
		target := filepath.Join(dstDir, filepath.FromSlash(f.Name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		b, err := readZipEntryBytes(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDiffZipAndApplyDirPatchMultiFileAndChain(t *testing.T) {
	tmp := t.TempDir()
	rng := rand.New(rand.NewSource(42))

	// Simulate an unchanged 512 KiB toolhub-core binary + unchanged 256 KiB nested flasher asset
	coreBin := make([]byte, 512*1024)
	rng.Read(coreBin)
	bundledTool := make([]byte, 256*1024)
	rng.Read(bundledTool)

	// Simulate a 256 KiB main app binary that changes slightly across v1 -> v2 -> v3
	appV1 := make([]byte, 256*1024)
	rng.Read(appV1)

	appV2 := append([]byte(nil), appV1...)
	copy(appV2[4096:], []byte("FACTORY_HOST_VERSION_0.5.45_PATCHED_PAYLOAD"))
	appV2 = append(appV2[:120000], append([]byte("NEW_FEATURE_BLOCK_V2"), appV2[120000:]...)...)

	appV3 := append([]byte(nil), appV2...)
	copy(appV3[8192:], []byte("FACTORY_HOST_VERSION_0.5.46_LOGO_AND_FIX"))

	v1Zip := filepath.Join(tmp, "app-1.0.0.zip")
	v2Zip := filepath.Join(tmp, "app-1.0.1.zip")
	v3Zip := filepath.Join(tmp, "app-1.0.2.zip")

	makeTestZip(t, v1Zip, map[string]struct {
		data []byte
		mode os.FileMode
	}{
		"app.exe":             {data: appV1, mode: 0o755},
		"toolhub-core.exe":    {data: coreBin, mode: 0o755},
		"bundled/jlink.zip":   {data: bundledTool, mode: 0o644},
		"toolhub.json":        {data: []byte(`{"version":"1.0.0"}`), mode: 0o644},
		"deprecated_old.txt":  {data: []byte("remove me in v2"), mode: 0o644},
	})
	makeTestZip(t, v2Zip, map[string]struct {
		data []byte
		mode os.FileMode
	}{
		"app.exe":             {data: appV2, mode: 0o755},
		"toolhub-core.exe":    {data: coreBin, mode: 0o755},
		"bundled/jlink.zip":   {data: bundledTool, mode: 0o644},
		"toolhub.json":        {data: []byte(`{"version":"1.0.1"}`), mode: 0o644},
		"added_in_v2.txt":     {data: []byte("hello v2"), mode: 0o644},
	})
	makeTestZip(t, v3Zip, map[string]struct {
		data []byte
		mode os.FileMode
	}{
		"app.exe":             {data: appV3, mode: 0o755},
		"toolhub-core.exe":    {data: coreBin, mode: 0o755},
		"bundled/jlink.zip":   {data: bundledTool, mode: 0o644},
		"toolhub.json":        {data: []byte(`{"version":"1.0.2"}`), mode: 0o644},
		"added_in_v2.txt":     {data: []byte("hello v2"), mode: 0o644},
	})

	p12 := filepath.Join(tmp, "v1-to-v2.patch")
	sz12, err := DiffZip(v1Zip, v2Zip, p12, "app.exe")
	if err != nil {
		t.Fatalf("DiffZip v1->v2 failed: %v", err)
	}
	if !IsDirDeltaPatch(p12) {
		t.Fatalf("expected IsDirDeltaPatch=true")
	}
	v2Info, _ := os.Stat(v2Zip)
	if sz12 >= v2Info.Size()/10 {
		t.Fatalf("expected tiny delta patch (<10%% of full zip), got %d vs full %d", sz12, v2Info.Size())
	}

	p23 := filepath.Join(tmp, "v2-to-v3.patch")
	if _, err := DiffZip(v2Zip, v3Zip, p23, "app.exe"); err != nil {
		t.Fatalf("DiffZip v2->v3 failed: %v", err)
	}

	// Simulate installed v1 directory, apply v1->v2 then v2->v3
	dirV1 := filepath.Join(tmp, "installed-v1")
	dirV2 := filepath.Join(tmp, "staged-v2")
	dirV3 := filepath.Join(tmp, "staged-v3")
	extractTestZip(t, v1Zip, dirV1)

	m12, err := ApplyDirPatch(dirV1, p12, dirV2)
	if err != nil {
		t.Fatalf("ApplyDirPatch v1->v2 failed: %v", err)
	}
	if m12.Format != DirDeltaFormat {
		t.Fatalf("unexpected format %q", m12.Format)
	}
	// Verify deprecated file was removed (not carried over) and new file added
	if _, err := os.Stat(filepath.Join(dirV2, "deprecated_old.txt")); !os.IsNotExist(err) {
		t.Fatalf("deprecated file should not exist in v2")
	}
	gotApp2, err := os.ReadFile(filepath.Join(dirV2, "app.exe"))
	if err != nil || !bytes.Equal(gotApp2, appV2) {
		t.Fatalf("reconstructed v2 app.exe mismatch")
	}
	gotCore2, err := os.ReadFile(filepath.Join(dirV2, "toolhub-core.exe"))
	if err != nil || !bytes.Equal(gotCore2, coreBin) {
		t.Fatalf("reused toolhub-core.exe mismatch")
	}

	if _, err := ApplyDirPatch(dirV2, p23, dirV3); err != nil {
		t.Fatalf("ApplyDirPatch v2->v3 failed: %v", err)
	}
	gotApp3, err := os.ReadFile(filepath.Join(dirV3, "app.exe"))
	if err != nil || !bytes.Equal(gotApp3, appV3) {
		t.Fatalf("reconstructed v3 app.exe mismatch")
	}

	// Tampered local file must be rejected cleanly so caller falls back to full ZIP
	if err := os.WriteFile(filepath.Join(dirV1, "toolhub-core.exe"), []byte("corrupted"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyDirPatch(dirV1, p12, filepath.Join(tmp, "staged-fail")); err == nil {
		t.Fatalf("expected error when reused file is tampered")
	}
}
