package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aq99198/ToolHub-sdk/manifest"
)

func TestScaffoldAndBuildWebProject(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "web-ble-demo")
	m := &manifest.Manifest{
		Type:     "web",
		ID:       "web-ble-demo",
		Name:     "BLE 网页测试工具",
		Version:  "1.0.0",
		Category: "蓝牙测试",
		Summary:  "纯前端测试工具",
	}
	if err := scaffoldProject(dir, m); err != nil {
		t.Fatalf("scaffoldProject web failed: %v", err)
	}
	loaded, err := manifest.Load(dir)
	if err != nil {
		t.Fatalf("manifest.Load failed: %v", err)
	}
	if _, err := writeProjectSkill(dir, nil); err != nil {
		t.Fatal(err)
	}
	res, err := buildProject(dir, loaded)
	if err != nil {
		t.Fatalf("buildProject web failed: %v", err)
	}
	if res.PackageType != "web" || res.Entry != "index.html" || len(res.RawSHA256) != 64 {
		t.Fatalf("unexpected web build result: %+v", res)
	}
	archive, err := zip.OpenReader(res.UploadFile)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	for _, file := range archive.File {
		if strings.HasPrefix(file.Name, ".agents/") {
			t.Fatalf("project Skill in Web package: %s", file.Name)
		}
	}
	if _, err := os.Stat(res.UploadFile); err != nil {
		t.Fatalf("upload zip missing: %v", err)
	}
}

func TestScaffoldGoWebProjectFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "uart-demo")
	m := &manifest.Manifest{
		Type:     "go-web",
		ID:       "uart-demo",
		Name:     "串口工具",
		Version:  "0.1.0",
		Category: "日志调试",
		Summary:  "测试",
	}
	if err := scaffoldProject(dir, m); err != nil {
		t.Fatalf("scaffoldProject go-web failed: %v", err)
	}
	for _, rel := range []string{"toolhub.json", "go.mod", "main.go", "web/index.html", "AGENTS.md"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("expected file %s missing: %v", rel, err)
		}
	}
}

func TestScaffoldGoNativeProjectUsesDeskUI(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "native-demo")
	m := &manifest.Manifest{
		Type:     "go-native",
		ID:       "native-demo",
		Name:     "原生桌面示例",
		Version:  "1.0.0",
		Category: "通用工具",
		Summary:  "基于 deskui 的开箱即用原生界面",
	}
	if err := scaffoldProject(dir, m); err != nil {
		t.Fatalf("scaffoldProject go-native failed: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	src := string(raw)
	if !strings.Contains(src, sdkModulePath+"/deskui") || !strings.Contains(src, "deskui.Shell(") {
		t.Fatalf("expected go-native starter to use deskui.Shell, got:\n%s", src)
	}
	if strings.Contains(src, "c.Column(") {
		t.Fatalf("legacy broken c.Column API should be removed from go-native template")
	}
}
