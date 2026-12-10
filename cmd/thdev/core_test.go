package main

import (
	"archive/zip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureCoreVerifiesArchiveAndCachedBinary(t *testing.T) {
	dir := t.TempDir()
	const name = "toolhub-core"
	zipPath := filepath.Join(t.TempDir(), "core.zip")
	file, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	member, err := writer.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("runtime")
	if _, err = member.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	digest, err := fileSHA256(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	asset := coreAsset{digest, fmt.Sprintf("%x", sha256.Sum256(data))}
	calls := 0
	fetch := func(string, string) (string, error) { calls++; return zipPath, nil }
	if _, err = ensureCore(dir, name, "x.zip", coreAsset{"wrong", asset.binarySHA}, fetch); err == nil {
		t.Fatal("accepted invalid archive")
	}
	if _, err = ensureCore(dir, name, "x.zip", coreAsset{digest, "wrong"}, fetch); err == nil {
		t.Fatal("accepted invalid binary")
	}
	if _, err = os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
		t.Fatal("failed check installed executable")
	}
	path, err := ensureCore(dir, name, "x.zip", asset, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ensureCore(dir, name, "x.zip", asset, fetch); err != nil || calls != 3 {
		t.Fatalf("cache miss: %v %d", err, calls)
	}
	if err = os.WriteFile(path, []byte("changed"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = ensureCore(dir, name, "x.zip", asset, fetch); err != nil || calls != 4 {
		t.Fatalf("cache repair failed: %v %d", err, calls)
	}
}

func TestDownloadCoreUsesDeveloperCredentials(t *testing.T) {
	const file = "toolhub-core-linux-amd64.zip"
	digest := strings.Repeat("a", 64)
	t.Setenv("TOOLHUB_DEV_TOKEN", "thdev_unit")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer thdev_unit" || r.URL.Path != "/api/dev/core/"+coreTag+"/"+digest+"/"+file {
			t.Error("错误的下载请求")
		}
		w.Write([]byte("zip"))
	}))
	defer srv.Close()
	t.Setenv("TOOLHUB_GATEWAY_URL", srv.URL)
	path, err := downloadCore(t.TempDir(), coreTag, file, digest, "")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "zip" {
		t.Fatalf("下载内容无效: %v", err)
	}
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, srv.URL, http.StatusFound) }))
	defer redirect.Close()
	t.Setenv("TOOLHUB_GATEWAY_URL", redirect.URL)
	if _, err = downloadCore(t.TempDir(), coreTag, file, digest, ""); err == nil {
		t.Fatal("不应跟随下载重定向")
	}
}
