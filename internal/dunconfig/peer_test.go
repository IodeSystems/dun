package dunconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPeerProviderResolvesToTheShareListener(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DUN_HOME", home)
	cfg := DunConfig{Provider: "desktop:corrallm", Providers: []ProviderConfig{
		{Name: "local", URL: "http://127.0.0.1:8111/v1", Key: "k"}, PeerProvider("desktop", "corrallm")}}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	// No listener: the URL says dund is not running.
	c := LoadConfig()
	p, _ := c.Named("desktop:corrallm")
	if !strings.Contains(p.URL, "dund-is-not-running") || p.Key != "" {
		t.Fatalf("no listener: %+v", p)
	}
	_ = os.MkdirAll(filepath.Join(home, "dund"), 0o700)
	b, _ := json.Marshal(map[string]string{"addr": "127.0.0.1:4555", "token": "local-tok"})
	if err := os.WriteFile(filepath.Join(home, "dund", "share.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	c = LoadConfig()
	p, _ = c.Named("desktop:corrallm")
	if p.URL != "http://127.0.0.1:4555/p/desktop/corrallm" || p.Key != "local-tok" || c.URL != p.URL || c.Key != "local-tok" {
		t.Fatalf("resolved: %+v (top %s)", p, c.URL)
	}
	// Saved again, the file keeps neither the address nor the token.
	if err := SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(home, "config.json"))
	if strings.Contains(string(raw), "local-tok") || strings.Contains(string(raw), "4555") {
		t.Fatalf("saved with the listener's address or token:\n%s", raw)
	}
	if l, _ := c.Named("local"); l.Key != "k" {
		t.Fatal("another provider's key was lost")
	}
}
