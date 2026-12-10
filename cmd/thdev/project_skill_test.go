package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFetchProjectSkill(t *testing.T) {
	for _, test := range []struct {
		name  string
		body  []byte
		valid bool
	}{
		{"official", bundledSkill, true},
		{"login page", []byte("<html>Sign in</html>"), false},
		{"wrong skill", []byte("---\nname: another-skill\n---\ncontent"), false},
		{"empty body", []byte("---\nname: toolhub-applet-dev\n---\n"), false},
		{"oversize", bytes.Repeat([]byte{'a'}, (1<<20)+1), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(test.body) }))
			defer server.Close()
			_, err := fetchSkill(server.URL)
			if (err == nil) != test.valid {
				t.Fatalf("fetchSkill: %v", err)
			}
		})
	}
}

func TestProjectSkillLifecycle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, filepath.FromSlash(skillPath))
	if _, err := writeProjectSkill(dir, nil); err != nil {
		t.Fatal(err)
	}
	checkFile := func(path string, want []byte) {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(b, want) {
			t.Fatalf("unexpected content of %s: %v", path, err)
		}
	}
	checkFile(path, bundledSkill)
	local := []byte("local edits\r\n")
	if err := os.WriteFile(path, local, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeProjectSkill(dir, nil); err != nil {
		t.Fatal(err)
	}
	checkFile(path, local)
	doc := []byte("updated\n")
	if _, err := writeProjectSkill(dir, doc); err != nil {
		t.Fatal(err)
	}
	checkFile(path, doc)
	if err := os.WriteFile(path, []byte("updated\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, err := writeProjectSkill(dir, doc); err != nil || status != "已是最新" {
		t.Fatalf("%s %v", status, err)
	}
	backups, err := filepath.Glob(path + ".*.bak")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups %v, %v", backups, err)
	}
	checkFile(backups[0], local)
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	if _, err := writeProjectSkill(dir, []byte("new")); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected permission error, got %v", err)
	}
	checkFile(path, []byte("updated\r\n"))
}

func TestProjectSkillStaysInProject(t *testing.T) {
	project, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(project, ".agents")); err != nil {
		t.Skip(err)
	}
	if _, err := writeProjectSkill(project, bundledSkill); err == nil {
		t.Fatal("accepted path outside project")
	}
	items, err := os.ReadDir(outside)
	if err != nil || len(items) != 0 {
		t.Fatalf("external directory changed: %v %v", items, err)
	}
}
