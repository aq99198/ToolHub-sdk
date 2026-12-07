package credentials

import (
	"path/filepath"
	"testing"
)

func TestSaveLoadAndDeleteProfile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "credentials.json")
	if err := SaveProfile(p, DefaultProfile, Profile{
		GatewayURL: "https://hub.example.com/",
		Token:      "thdev_abcdef123456",
	}); err != nil {
		t.Fatalf("SaveProfile failed: %v", err)
	}
	st, err := LoadFile(p)
	if err != nil {
		t.Fatalf("LoadFile failed: %v", err)
	}
	got := st[DefaultProfile]
	if got.GatewayURL != "https://hub.example.com" || got.Token != "thdev_abcdef123456" {
		t.Fatalf("unexpected profile: %+v", got)
	}
	if err := DeleteProfile(p, DefaultProfile); err != nil {
		t.Fatalf("DeleteProfile failed: %v", err)
	}
	st2, _ := LoadFile(p)
	if _, ok := st2[DefaultProfile]; ok {
		t.Fatalf("expected profile deleted")
	}
}
