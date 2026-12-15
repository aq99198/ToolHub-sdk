package main

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/aq99198/ToolHub-sdk/manifest"
	"github.com/aq99198/ToolHub-sdk/updater"
)

func writeFakeGzipBuild(t *testing.T, dir, name string, raw []byte) *buildResult {
	t.Helper()
	gzPath := filepath.Join(dir, name)
	f, err := os.Create(gzPath)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	if _, err := gz.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(gzPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return &buildResult{
		TargetPlatform:   "windows/amd64",
		UploadFile:       gzPath,
		OriginalFilename: name,
		PackageType:      "exe",
		Compressed:       "gzip",
		Entry:            "demo.exe",
		RawSHA256:        hex.EncodeToString(sum[:]),
		UploadSize:       fi.Size(),
	}
}

func TestPublishFeedArtifactsDeltaEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	feedDir := filepath.Join(tmp, "release-feed")
	artDir := filepath.Join(tmp, "artifacts")
	if err := os.MkdirAll(artDir, 0o755); err != nil {
		t.Fatal(err)
	}

	rng := rand.New(rand.NewSource(20261209))
	v1Raw := make([]byte, 256*1024)
	_, _ = rng.Read(v1Raw)
	v2Raw := append([]byte(nil), v1Raw...)
	copy(v2Raw[4096:], []byte("delta-upgrade-payload-v1.0.1"))

	// Publish v1.0.0 baseline
	m1 := &manifest.Manifest{ID: "demo-tool", Name: "Demo", Version: "1.0.0", Changelog: "init"}
	res1 := writeFakeGzipBuild(t, artDir, "demo-1.0.0.exe.gz", v1Raw)
	if err := publishFeedArtifacts(m1, []*buildResult{res1}, feedDir, ""); err != nil {
		t.Fatalf("publish v1 failed: %v", err)
	}

	// Publish v1.0.1 delta
	m2 := &manifest.Manifest{ID: "demo-tool", Name: "Demo", Version: "1.0.1", Changelog: "hotfix"}
	res2 := writeFakeGzipBuild(t, artDir, "demo-1.0.1.exe.gz", v2Raw)
	if err := publishFeedArtifacts(m2, []*buildResult{res2}, feedDir, ""); err != nil {
		t.Fatalf("publish v2 failed: %v", err)
	}

	// Serve via release feed handler
	srv := httptest.NewServer(newReleaseFeedHandler(feedDir))
	defer srv.Close()

	// Verify .raw-cache is never exposed
	resp, err := http.Get(srv.URL + "/.raw-cache/windows-amd64/" + res1.RawSHA256 + ".bin")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for .raw-cache, got %d", resp.StatusCode)
	}

	// Run updater client against served feed from v1.0.0 exe
	curExe := filepath.Join(tmp, "demo.exe")
	if err := os.WriteFile(curExe, v1Raw, 0o755); err != nil {
		t.Fatal(err)
	}
	mgr := updater.NewManager(updater.Config{
		ToolID:         "demo-tool",
		CurrentVersion: "1.0.0",
		Platform:       "windows/amd64",
		CurrentExePath: curExe,
		Source:         "manifest",
		URL:            srv.URL + "/latest.json",
	})
	chk, err := mgr.Check(context.Background())
	if err != nil {
		t.Fatalf("check failed: %v", err)
	}
	if !chk.HasUpdate || chk.LatestVersion != "1.0.1" {
		t.Fatalf("unexpected check result: %+v", chk)
	}
	if !chk.PatchAvailable || chk.PatchHops != 1 || chk.PatchBytes <= 0 || chk.PatchBytes >= chk.FullBytes/10 {
		t.Fatalf("expected tiny 1-hop delta patch, got %+v", chk)
	}

	prep, err := mgr.Prepare(context.Background(), *chk.Release, curExe)
	if err != nil {
		t.Fatalf("prepare failed: %v", err)
	}
	defer prep.Cleanup()
	if !prep.UsedDelta || prep.DeltaHops != 1 {
		t.Fatalf("expected delta apply, got %+v", prep)
	}
	gotRaw, err := os.ReadFile(prep.NewPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(gotRaw)
	if hex.EncodeToString(sum[:]) != res2.RawSHA256 {
		t.Fatalf("patched binary hash mismatch")
	}
}
