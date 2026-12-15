package applet

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveDataDir_EnvAndLegacyMigration(t *testing.T) {
	tmp := t.TempDir()
	installDir := filepath.Join(tmp, "apps", "demo-app")
	exePath := filepath.Join(installDir, "demo-app.exe")
	legacyData := filepath.Join(installDir, "data", "demo-app")
	if err := os.MkdirAll(filepath.Join(legacyData, "recipes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyData, "recipes", "custom.json"), []byte(`{"id":"custom"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Explicit -data flag always wins.
	explicit := filepath.Join(tmp, "explicit")
	t.Setenv("TOOLHUB_DATA_DIR", filepath.Join(tmp, "host-data", "demo-app"))
	if got := ResolveDataDir(explicit, "demo-app", exePath); got != explicit {
		t.Fatalf("expected explicit flag %q, got %q", explicit, got)
	}

	// 2. TOOLHUB_DATA_DIR migrates legacy <exeDir>/data/<id> once when empty.
	hostData := filepath.Join(tmp, "host-data", "demo-app")
	t.Setenv("TOOLHUB_DATA_DIR", hostData)
	got := ResolveDataDir("", "demo-app", exePath)
	if got != hostData {
		t.Fatalf("expected hostData %q, got %q", hostData, got)
	}
	migrated, err := os.ReadFile(filepath.Join(hostData, "recipes", "custom.json"))
	if err != nil || string(migrated) != `{"id":"custom"}` {
		t.Fatalf("expected legacy recipe migrated, got %q err=%v", string(migrated), err)
	}

	// 3. Subsequent calls do not overwrite newer files in hostData.
	if err := os.WriteFile(filepath.Join(hostData, "recipes", "custom.json"), []byte(`{"id":"v2"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(legacyData, "recipes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyData, "recipes", "custom.json"), []byte(`{"id":"stale"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = ResolveDataDir("", "demo-app", exePath)
	after, _ := os.ReadFile(filepath.Join(hostData, "recipes", "custom.json"))
	if string(after) != `{"id":"v2"}` {
		t.Fatalf("expected non-empty hostData untouched, got %q", string(after))
	}

	// 4. Without env var, falls back to portable <exeDir>/data/<id>.
	t.Setenv("TOOLHUB_DATA_DIR", "")
	if got := ResolveDataDir("", "demo-app", exePath); got != legacyData {
		t.Fatalf("expected portable fallback %q, got %q", legacyData, got)
	}
}
