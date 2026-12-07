package manifest

import "testing"

func TestCompareVersion(t *testing.T) {
	if CompareVersion("1.2.10", "1.2.3") <= 0 {
		t.Fatalf("expected 1.2.10 > 1.2.3")
	}
	if CompareVersion("v1.0.0", "1.0.0") != 0 {
		t.Fatalf("expected v1.0.0 == 1.0.0")
	}
	if CompareVersion("1.0.0-rc1", "1.0.0") >= 0 {
		t.Fatalf("expected prerelease < release")
	}
}

func TestValidateManifest(t *testing.T) {
	m := &Manifest{Type: "go-web", ID: "uart-sniffer", Name: "串口工具", Version: "1.0.0"}
	m.Normalize()
	if err := m.Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	bad := &Manifest{Type: "go-web", ID: "Bad ID!", Name: "x", Version: "1.0.0"}
	if err := bad.Validate(); err == nil {
		t.Fatalf("expected invalid id error")
	}

	conf := &Manifest{Type: "go-web", ID: "dock-cert", Name: "证书工具", Version: "1.4.0", Tags: []string{"产测", "高密级"}}
	conf.Normalize()
	if err := conf.Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := conf.EffectiveVisibility(); got != "confidential" {
		t.Fatalf("expected confidential promoted by tag, got %q", got)
	}

	badVis := &Manifest{Type: "go-web", ID: "dock-cert", Name: "证书工具", Version: "1.4.0", Visibility: "secret"}
	badVis.Normalize()
	if err := badVis.Validate(); err == nil {
		t.Fatalf("expected invalid visibility error")
	}
}

func TestValidatePlatforms(t *testing.T) {
	// Default platforms: web -> ["any"], go-web -> ["windows/amd64"]
	w := &Manifest{Type: "web", ID: "ble-web", Name: "Web 蓝牙", Version: "1.0.0"}
	w.Normalize()
	if err := w.Validate(); err != nil || len(w.Platforms) != 1 || w.Platforms[0] != "any" {
		t.Fatalf("expected web default platforms=[any], got %v err=%v", w.Platforms, err)
	}

	g := &Manifest{Type: "go-web", ID: "multi-app", Name: "多端工具", Version: "1.0.0", Platforms: []string{"windows/amd64", "darwin/arm64", "linux/amd64"}}
	g.Normalize()
	if err := g.Validate(); err != nil {
		t.Fatalf("expected valid multi-platform manifest, got %v", err)
	}

	// Native cannot declare "any"
	badNativeAny := &Manifest{Type: "go-web", ID: "multi-app", Name: "多端工具", Version: "1.0.0", Platforms: []string{"any"}}
	badNativeAny.Normalize()
	if err := badNativeAny.Validate(); err == nil {
		t.Fatalf("expected error when native declares any")
	}

	// Web cannot declare windows/amd64
	badWebWin := &Manifest{Type: "web", ID: "ble-web", Name: "Web 蓝牙", Version: "1.0.0", Platforms: []string{"windows/amd64"}}
	badWebWin.Normalize()
	if err := badWebWin.Validate(); err == nil {
		t.Fatalf("expected error when web declares windows/amd64")
	}

	// Generic cannot map .exe to darwin/arm64
	badGenMacExe := &Manifest{Type: "generic", ID: "legacy-exe", Name: "旧工具", Version: "1.0.0", Platforms: []string{"darwin/arm64"}, Artifact: "dist/tool.exe"}
	badGenMacExe.Normalize()
	if err := badGenMacExe.Validate(); err == nil {
		t.Fatalf("expected error when generic darwin/arm64 uses .exe")
	}
}
