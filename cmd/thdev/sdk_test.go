package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/module"
)

func TestUpgradeSDKVerifiesBuildBeforeReplacingDependencies(t *testing.T) {
	escaped, err := module.EscapePath(sdkModulePath)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file := strings.TrimPrefix(r.URL.Path, "/"+escaped+"/@v/")
		ext := filepath.Ext(file)
		version := strings.TrimSuffix(file, ext)
		if version != "v0.0.1" && version != "v0.0.2" {
			http.NotFound(w, r)
			return
		}
		mod := "module " + sdkModulePath + "\n\ngo 1.25.0\n"
		switch ext {
		case ".mod":
			fmt.Fprint(w, mod)
		case ".info":
			fmt.Fprintf(w, `{"Version":%q,"Time":"2026-01-01T00:00:00Z"}`, version)
		case ".zip":
			var data bytes.Buffer
			archive := zip.NewWriter(&data)
			for name, content := range map[string]string{"go.mod": mod, "api/api.go": "package api\nfunc Probe() {}\n"} {
				f, err := archive.Create(sdkModulePath + "@" + version + "/" + name)
				if err != nil {
					t.Error(err)
					return
				}
				fmt.Fprint(f, content)
			}
			if err := archive.Close(); err != nil {
				t.Error(err)
				return
			}
			_, _ = w.Write(data.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer proxy.Close()
	t.Setenv("GOPROXY", proxy.URL)
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GONOPROXY", "none")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOMODCACHE", t.TempDir())

	const oldVersion = "v0.0.1"
	const newVersion = "v0.0.2"
	original := "module example.com/old-applet\n\ngo 1.25.0\n\nrequire " + sdkModulePath + " " + oldVersion + "\n"
	for _, tc := range []struct{ name, entry, replacement, want string }{
		{name: "success", entry: "Probe", want: newVersion},
		{name: "incompatible", entry: "RemovedAPI", want: oldVersion},
		{name: "local-replace", entry: "Probe", replacement: "\nreplace " + sdkModulePath + " => ../sdk\n", want: oldVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			modPath := filepath.Join(dir, "go.mod")
			if err := os.WriteFile(modPath, []byte(original+tc.replacement), 0o644); err != nil {
				t.Fatal(err)
			}
			entry := fmt.Sprintf("package main\nimport %q\nfunc main() { api.%s() }\n", sdkModulePath+"/api", tc.entry)
			if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(entry), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := upgradeSDK(dir, ".", newVersion)
			if (err != nil) != (tc.name == "incompatible") {
				t.Fatalf("升级结果不符: %v", err)
			}
			if err != nil && !strings.Contains(err.Error(), "RemovedAPI") {
				t.Fatalf("应在编译迁移后的项目时失败: %v", err)
			}
			data, err := os.ReadFile(modPath)
			if err != nil || !strings.Contains(string(data), sdkModulePath+" "+tc.want) {
				t.Fatalf("依赖文件内容不符: %s, %v", data, err)
			}
			if tc.want == oldVersion && string(data) != original+tc.replacement {
				t.Fatal("未升级时不应改写 go.mod")
			}
			_, err = os.Stat(filepath.Join(dir, "go.sum"))
			if tc.want == newVersion && err != nil || tc.want == oldVersion && !os.IsNotExist(err) {
				t.Fatalf("go.sum 与升级结果不符: %v", err)
			}
		})
	}
}
