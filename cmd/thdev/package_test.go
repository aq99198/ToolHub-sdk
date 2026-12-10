package main

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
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
	if _, err := assemblePackage(dir, config, "bad"); err == nil || !strings.Contains(err.Error(), "SHA256 不匹配") {
		t.Fatalf("未拒绝哈希不匹配的依赖: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bad")); !os.IsNotExist(err) {
		t.Fatalf("校验失败时仍产生了发布目录: %v", err)
	}

	write("lock.json", `{"sha256":"`+sha+`"}`)
	out, err := assemblePackage(dir, config, "")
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
