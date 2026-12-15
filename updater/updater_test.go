package updater

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aq99198/ToolHub-sdk/bindiff"
)

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256HexBytes(raw []byte) string {
	s := sha256.Sum256(raw)
	return hex.EncodeToString(s[:])
}

func TestGatewayUpdateCheckPrepareAndSwap(t *testing.T) {
	newPayload := []byte("MZ-NEW-BINARY-V0.4.0-CONTENT")
	newSHA := sha256HexBytes(newPayload)
	gzPayload := gzipBytes(t, newPayload)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer thdep_secret_token_123456" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/release/factory-test-host/latest":
			if got := r.URL.Query().Get("platform"); got != "windows/amd64" {
				t.Fatalf("unexpected platform query: %q", got)
			}
			_ = json.NewEncoder(w).Encode(ReleaseInfo{
				ToolID:      "factory-test-host",
				Platform:    "windows/amd64",
				Version:     "0.4.0",
				Changelog:   "修复若干缺陷并新增独立自更新",
				URL:         srv.URL + "/tools/factory-test-host/factory-test-host-0.4.0.exe.gz",
				GzipURL:     srv.URL + "/tools/factory-test-host/factory-test-host-0.4.0.exe.gz",
				Compression: "gzip",
				SHA256:      newSHA,
				Size:        int64(len(newPayload)),
				GzipSize:    int64(len(gzPayload)),
			})
		case "/tools/factory-test-host/factory-test-host-0.4.0.exe.gz":
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(gzPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewManager(Config{
		ToolID:         "factory-test-host",
		CurrentVersion: "0.3.1",
		Platform:       "windows/amd64",
		Source:         "gateway",
		URL:            srv.URL,
		Token:          "thdep_secret_token_123456",
		HTTPClient:     srv.Client(),
	})

	chk, err := mgr.Check(context.Background())
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !chk.HasUpdate || chk.LatestVersion != "0.4.0" || chk.Release == nil {
		t.Fatalf("expected HasUpdate=true v0.4.0, got %+v", chk)
	}

	// Verify token is masked in PublicConfig
	st := mgr.Status()
	if !st.Config.HasToken || strings.Contains(st.Config.TokenMasked, "secret") {
		t.Fatalf("expected masked token, got %+v", st.Config)
	}

	// Prepare and atomically swap a simulated executable in TempDir
	dir := t.TempDir()
	fakeExe := filepath.Join(dir, "factory-test-host.exe")
	if err := os.WriteFile(fakeExe, []byte("OLD-BINARY-V0.3.1"), 0o755); err != nil {
		t.Fatal(err)
	}

	prep, err := mgr.Prepare(context.Background(), *chk.Release, fakeExe)
	if err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}
	if _, err := prep.SwapBinary(); err != nil {
		t.Fatalf("SwapBinary failed: %v", err)
	}

	gotBytes, err := os.ReadFile(fakeExe)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotBytes, newPayload) {
		t.Fatalf("swapped executable mismatch: got %q", string(gotBytes))
	}

	// CleanupOldBinaries should remove leftover *.old files
	CleanupOldBinaries(fakeExe)
	if _, err := os.Stat(fakeExe + ".old"); !os.IsNotExist(err) {
		t.Fatalf("expected %s.old to be removed", fakeExe)
	}
}

func TestPrepareRejectsCorruptedSHA256(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("CORRUPTED-PAYLOAD"))
	}))
	defer srv.Close()

	mgr := NewManager(Config{
		ToolID:         "demo",
		CurrentVersion: "0.1.0",
		URL:            srv.URL + "/latest.json",
		HTTPClient:     srv.Client(),
	})

	dir := t.TempDir()
	fakeExe := filepath.Join(dir, "demo.exe")
	_ = os.WriteFile(fakeExe, []byte("OLD"), 0o755)

	_, err := mgr.Prepare(context.Background(), ReleaseInfo{
		Version: "0.2.0",
		URL:     srv.URL + "/demo.exe",
		SHA256:  strings.Repeat("a", 64),
	}, fakeExe)
	if err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected SHA-256 verification error, got %v", err)
	}
	if _, statErr := os.Stat(fakeExe + ".new"); !os.IsNotExist(statErr) {
		t.Fatalf("expected corrupted .new staging file to be removed")
	}
}

func TestStaticManifestAndConfigPersistence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"version":   "1.2.0",
			"changelog": "局域网内网发版",
			"platforms": map[string]any{
				"linux/amd64": map[string]any{
					"url":    "factory-test-host-1.2.0-linux-amd64.gz",
					"sha256": strings.Repeat("b", 64),
				},
			},
		})
	}))
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "update.json")
	mgr := NewManager(Config{
		ToolID:         "factory-test-host",
		CurrentVersion: "1.1.0",
		Platform:       "linux/amd64",
		ConfigPath:     cfgPath,
		HTTPClient:     srv.Client(),
	})

	auto := true
	pub, err := mgr.UpdateConfig("manifest", srv.URL+"/releases/latest.json", "tok_lan_1234567890", false, &auto)
	if err != nil {
		t.Fatalf("UpdateConfig failed: %v", err)
	}
	if !pub.Configured || !pub.AutoCheckOnStart || pub.Source != "manifest" {
		t.Fatalf("unexpected PublicConfig: %+v", pub)
	}

	chk, err := mgr.Check(context.Background())
	if err != nil {
		t.Fatalf("manifest Check failed: %v", err)
	}
	if !chk.HasUpdate || chk.LatestVersion != "1.2.0" {
		t.Fatalf("expected v1.2.0 update, got %+v", chk)
	}

	// Reload from disk into a fresh Manager and verify persistence
	mgr2 := NewManager(Config{
		ToolID:         "factory-test-host",
		CurrentVersion: "1.1.0",
		Platform:       "linux/amd64",
		ConfigPath:     cfgPath,
	})
	st2 := mgr2.Status()
	if st2.Config.URL != srv.URL+"/releases/latest.json" || !st2.Config.HasToken {
		t.Fatalf("expected persisted config from %s, got %+v", cfgPath, st2.Config)
	}
}

func TestMultiHopDeltaPatchChainAndFallback(t *testing.T) {
	// Construct 3 simulated executable versions (256 KB incompressible payload like real Go binaries): v1 -> v2 -> v3
	rng := rand.New(rand.NewSource(99))
	v1 := make([]byte, 256*1024)
	rng.Read(v1)
	v2 := append([]byte(nil), v1...)
	copy(v2[1024:], []byte("PATCHED-TO-VERSION-2.0.0-CONTENT"))
	v3 := append([]byte(nil), v2...)
	copy(v3[8192:], []byte("PATCHED-TO-VERSION-3.0.0-FINAL!!"))

	sha1 := sha256HexBytes(v1)
	sha2 := sha256HexBytes(v2)
	sha3 := sha256HexBytes(v3)
	p12, err := bindiff.Diff(v1, v2)
	if err != nil {
		t.Fatal(err)
	}
	p23, err := bindiff.Diff(v2, v3)
	if err != nil {
		t.Fatal(err)
	}
	v3Gz := gzipBytes(t, v3)

	fullDownloadHits := 0
	patchDownloadHits := 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_ = json.NewEncoder(w).Encode(ReleaseInfo{
				Version:     "3.0.0",
				URL:         srv.URL + "/app-3.0.0.exe.gz",
				GzipURL:     srv.URL + "/app-3.0.0.exe.gz",
				Compression: "gzip",
				SHA256:      sha3,
				Size:        int64(len(v3)),
				GzipSize:    int64(len(v3Gz)),
				Patches: []PatchInfo{
					{FromVersion: "1.0.0", FromSHA256: sha1, ToVersion: "2.0.0", ToSHA256: sha2, URL: "patches/1-to-2.patch", Size: int64(len(p12))},
					{FromVersion: "2.0.0", FromSHA256: sha2, ToVersion: "3.0.0", ToSHA256: sha3, URL: "patches/2-to-3.patch", Size: int64(len(p23))},
				},
			})
		case "/patches/1-to-2.patch":
			patchDownloadHits++
			_, _ = w.Write(p12)
		case "/patches/2-to-3.patch":
			patchDownloadHits++
			_, _ = w.Write(p23)
		case "/app-3.0.0.exe.gz":
			fullDownloadHits++
			_, _ = w.Write(v3Gz)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	fakeExe := filepath.Join(dir, "app.exe")
	if err := os.WriteFile(fakeExe, v1, 0o755); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(Config{
		ToolID:         "app",
		CurrentVersion: "1.0.0",
		CurrentExePath: fakeExe,
		Source:         "manifest",
		URL:            srv.URL + "/latest.json",
		HTTPClient:     srv.Client(),
	})

	// Check should detect the 2-hop delta chain!
	chk, err := mgr.Check(context.Background())
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !chk.HasUpdate || !chk.PatchAvailable || chk.PatchHops != 2 {
		t.Fatalf("expected 2-hop delta patch available, got %+v", chk)
	}

	// Prepare should apply the 2-hop delta WITHOUT downloading the full gzip package!
	prep, err := mgr.Prepare(context.Background(), *chk.Release, fakeExe)
	if err != nil {
		t.Fatalf("Prepare delta failed: %v", err)
	}
	if !prep.UsedDelta || prep.DeltaHops != 2 || fullDownloadHits != 0 || patchDownloadHits != 2 {
		t.Fatalf("expected delta path (used=%v hops=%d fullHits=%d patchHits=%d reason=%q)", prep.UsedDelta, prep.DeltaHops, fullDownloadHits, patchDownloadHits, prep.DeltaFallbackReason)
	}
	if _, err := prep.SwapBinary(); err != nil {
		t.Fatalf("SwapBinary failed: %v", err)
	}
	got, _ := os.ReadFile(fakeExe)
	if !bytes.Equal(got, v3) {
		t.Fatal("reconstructed v3 binary mismatch")
	}
}
