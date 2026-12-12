package bundleupdate

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testBundle(t *testing.T, version, toolID string) string {
	t.Helper()
	files := map[string]string{
		"fixture.exe":  "new executable",
		coreName:       "new Core",
		lockName:       fmt.Sprintf(`{"platform":"windows/amd64","binary_sha256":"%x"}`, sha256.Sum256([]byte("new Core"))),
		"toolhub.json": fmt.Sprintf(`{"id":%q,"version":%q,"platforms":["windows/amd64","linux/amd64"]}`, toolID, version),
	}
	var sums strings.Builder
	for name, body := range files {
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256([]byte(body)), name)
	}
	files["SHA256SUMS"] = sums.String()
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "update.zip")
	if err := os.WriteFile(path, archive.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".sha256", fmt.Appendf(nil, "%x  update.zip\n", sha256.Sum256(archive.Bytes())), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInstallBundleKeepsDataAndUpdatesCore(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint("rollback=", fail), func(t *testing.T) {
			dir := t.TempDir()
			exe := filepath.Join(dir, "fixture.exe")
			initial := map[string]string{"fixture.exe": "old executable", coreName: "old Core", "settings.json": "original data"}
			for name, body := range initial {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			pkg := testBundle(t, "1.2.4", "fixture")
			p, err := Prepare(pkg, exe, "fixture", "1.2.3")
			if err != nil {
				t.Fatal(err)
			}
			defer p.Cleanup()
			if fail {
				if err := os.Remove(filepath.Join(p.stage, "fixture.exe")); err != nil {
					t.Fatal(err)
				}
			}
			backup, err := p.Install()
			if (err != nil) != fail {
				t.Fatalf("Install error = %v", err)
			}
			if !fail {
				initial["fixture.exe"] = "new executable"
				initial[coreName] = "new Core"
				if old, err := os.ReadFile(filepath.Join(backup, coreName)); err != nil || string(old) != "old Core" {
					t.Fatalf("Core backup = %q, %v", old, err)
				}
			}
			for name, want := range initial {
				got, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(got) != want {
					t.Fatalf("%s = %q, %v, want %q", name, got, err, want)
				}
			}
		})
	}
}

func TestPrepareRejectsWrongAppSameVersionAndCorruption(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "fixture.exe")
	if err := os.WriteFile(exe, []byte("old executable"), 0o600); err != nil {
		t.Fatal(err)
	}
	pkg := testBundle(t, "1.2.4", "fixture")
	for _, tc := range []struct{ id, version, expected string }{
		{"another-app", "1.2.3", "不匹配"},
		{"fixture", "1.2.4", "须高于"},
	} {
		if p, err := Prepare(pkg, exe, tc.id, tc.version); p != nil || err == nil || !strings.Contains(err.Error(), tc.expected) {
			t.Fatalf("unexpected prepare result: %v, %v", p, err)
		}
	}
	if err := os.WriteFile(pkg+".sha256", []byte(strings.Repeat("0", 64)), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, err := Prepare(pkg, exe, "fixture", "1.2.3"); p != nil || err == nil || !strings.Contains(err.Error(), "SHA256") {
		t.Fatalf("corrupt package result: %v, %v", p, err)
	}
}
