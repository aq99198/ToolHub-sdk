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
