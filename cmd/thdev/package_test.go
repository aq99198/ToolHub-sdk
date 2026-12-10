package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aq99198/ToolHub-sdk/manifest"
)

func TestAssemblePackageVerifiesDependencyAndPreservesFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("toolhub.json", `{"type":"generic","id":"example-tool","name":"样例工具","version":"1.0.0","platforms":["linux/amd64"]}`)
	write("example", "app bytes")
	write("runtime", "runtime bytes")
	dependency := filepath.Join(dir, "runtime.zip")
	if err := zipFileList(dir, []string{"runtime"}, dependency); err != nil {
		t.Fatal(err)
	}
	sha, err := fileSHA256(dependency)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "package.json")
	cfg := packageConfig{
		Platform: "linux/amd64", Entry: "example",
		Files: []packageFile{
			{Source: "example"},
			{Source: "runtime.zip", ZipEntry: "runtime", SHA256File: "lock.json", Target: "lib/runtime"},
		},
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	write("package.json", string(data))
	write("lock.json", `{"sha256":"`+strings.Repeat("0", 64)+`"}`)
	if _, err := assemblePackage(dir, config, "bad", ""); err == nil || !strings.Contains(err.Error(), "SHA256 不匹配") {
		t.Fatalf("未拒绝哈希不匹配的依赖: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bad")); !os.IsNotExist(err) {
		t.Fatalf("校验失败时仍产生了发布目录: %v", err)
	}

	write("lock.json", `{"sha256":"`+sha+`"}`)
	out, err := assemblePackage(dir, config, "", "")
	if err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Load(out)
	if err != nil {
		t.Fatal(err)
	}
	if m.Type != "generic" || m.Entry != "example" || !m.HasPlatform("linux/amd64") {
		t.Fatalf("发布清单错误: %+v", m)
	}
	archive, err := zip.OpenReader(filepath.Join(out, m.Artifact))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	file, err := archive.Open("lib/runtime")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	got, err := io.ReadAll(file)
	if err != nil || string(got) != "runtime bytes" {
		t.Fatalf("依赖文件内容变化: %q (%v)", got, err)
	}
}

func TestPackageDownloadsLockedTargetAndReusesCache(t *testing.T) {
	dir := t.TempDir()
	cache := t.TempDir()
	t.Setenv("LOCALAPPDATA", cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	t.Setenv("TOOLHUB_DEV_TOKEN", "thdev_package_test")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("toolhub.json", `{"type":"generic","id":"sample","name":"样例","version":"1.0.0","platforms":["darwin/arm64"]}`)
	write("config.json", `{"platform":"darwin/arm64","entry":"bin/app","core_lock":"lock.json","files":[{"source":"app","target":"bin/app"}]}`)
	write("app", "app")
	write("toolhub-core", "locked runtime")
	z := filepath.Join(dir, "fixture.zip")
	if err := zipFileList(dir, []string{"toolhub-core"}, z); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(z)
	if err != nil {
		t.Fatal(err)
	}
	archiveSHA := fmt.Sprintf("%x", sha256.Sum256(body))
	binarySHA := fmt.Sprintf("%x", sha256.Sum256([]byte("locked runtime")))
	writeLock := func(tag, platform, archive, binary string) {
		write("lock.json", fmt.Sprintf(`{"tag":%q,"platform":%q,"sha256":%q,"binary_sha256":%q}`, tag, platform, archive, binary))
	}
	const tag = "core-v0.8.4"
	const target = "darwin/arm64"
	wantURL := "/api/dev/core/" + tag + "/" + archiveSHA + "/toolhub-core-darwin-arm64.zip"
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != wantURL || r.Header.Get("Authorization") != "Bearer thdev_package_test" {
			t.Error("未按配方和指定授权下载")
		}
		w.Write(body)
	}))
	defer srv.Close()
	t.Setenv("TOOLHUB_GATEWAY_URL", srv.URL)
	writeLock(tag, target, archiveSHA, binarySHA)
	config := filepath.Join(dir, "config.json")
	for _, out := range []string{"cold", "warm"} {
		if out == "warm" {
			t.Setenv("TOOLHUB_GATEWAY_URL", "http://127.0.0.1:1")
		}
		result, err := assemblePackage(dir, config, out, "")
		if err != nil {
			t.Fatal(err)
		}
		bundle, err := zip.OpenReader(filepath.Join(result, "sample-1.0.0-darwin-arm64.zip"))
		if err != nil {
			t.Fatal(err)
		}
		if len(bundle.File) != 4 {
			t.Fatalf("意外的文件数量 %d", len(bundle.File))
		}
		for _, name := range []string{"bin/app", "bin/toolhub-core"} {
			info, err := bundle.Reader.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			st, err := info.Stat()
			info.Close()
			if err != nil || st.Mode()&0111 == 0 {
				t.Fatalf("%s 缺少执行权限", name)
			}
		}
		b, err := fs.ReadFile(&bundle.Reader, "bin/toolhub-core")
		bundle.Close()
		if err != nil || string(b) != "locked runtime" {
			t.Fatalf("Core 内容不符: %v", err)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("应只下载一次，实际 %d 次", requests.Load())
	}
	for _, tc := range []struct{ tag, platform, binary, message string }{
		{tag, "linux/amd64", binarySHA, "不一致"},
		{"../core", target, binarySHA, "标签"},
		{tag, target, "", "binary_sha256"},
		{coreTag, target, binarySHA, "已发布"},
	} {
		writeLock(tc.tag, tc.platform, archiveSHA, tc.binary)
		if _, err := assemblePackage(dir, config, "invalid", ""); err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Fatalf("未拒绝无效锁文件: %v", err)
		}
	}
	writeLock(tag, target, archiveSHA, strings.Repeat("0", 64))
	t.Setenv("TOOLHUB_GATEWAY_URL", srv.URL)
	if _, err := assemblePackage(dir, config, "invalid", ""); err == nil || !strings.Contains(err.Error(), "运行时 SHA256") {
		t.Fatalf("应在入包前复核缓存与下载结果: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "invalid")); !os.IsNotExist(err) {
		t.Fatalf("校验失败后产生发布目录: %v", err)
	}
}
