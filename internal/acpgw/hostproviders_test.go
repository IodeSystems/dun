package acpgw

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// The host window's Providers rows and the New host step's "use a model
// another host shares" (docs/dun-acp.md "Sharing between hosts"): /host
// lists dun's providers with no URL or key, and POST /setup-model takes a
// saved provider by name (a peer one), saving no URL or key for it.
func TestHostProvidersAndSharedModel(t *testing.T) {
	dunHome := t.TempDir()
	t.Setenv("DUN_HOME", dunHome)
	const secret = "sk-not-in-any-answer"
	cfg := `{"providers":[
	  {"name":"openrouter","url":"https://openrouter.ai/api/v1","key":"` + secret + `"},
	  {"name":"ollama","url":"http://127.0.0.1:11434/v1"},
	  {"name":"desktop:corrallm","kind":"peer"}],
	 "provider":"openrouter","url":"https://openrouter.ai/api/v1","key":"` + secret + `","model":"x"}`
	if err := os.WriteFile(filepath.Join(dunHome, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	_, hs := newTestServer(t)
	do := func(method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, hs.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, strings.TrimSpace(string(b))
	}

	c, b := do("GET", "/host", "")
	if c != 200 {
		t.Fatalf("/host: %d %s", c, b)
	}
	for _, want := range []string{
		`{"name":"openrouter","at":"openrouter.ai","key":true,"active":true,"zdr":"openrouter"}`,
		`{"name":"ollama","at":"127.0.0.1","local":true,"zdr":"local"}`,
		`{"name":"desktop:corrallm","kind":"peer","zdr":"shared"}`,
	} {
		if !strings.Contains(b, want) {
			t.Errorf("/host lacks %s: %s", want, b)
		}
	}
	if strings.Contains(b, secret) || strings.Contains(b, "11434") {
		t.Fatalf("/host says a key or a URL: %s", b)
	}

	if c, b := do("POST", "/setup-model", `{"provider":"office:nothing","model":"m"}`); c != 404 {
		t.Fatalf("an unknown provider: %d %s", c, b)
	}
	if c, b := do("POST", "/setup-model", `{"provider":"desktop:corrallm","url":"http://x","model":"m"}`); c != 400 {
		t.Fatalf("a provider and a URL: %d %s", c, b)
	}
	c, b = do("POST", "/setup-model", `{"provider":"desktop:corrallm","model":"qwen3"}`)
	if c != 200 || !strings.Contains(b, `"provider":"desktop:corrallm"`) || !strings.Contains(b, `"configured":true`) {
		t.Fatalf("setup with a shared provider: %d %s", c, b)
	}
	saved, _ := os.ReadFile(filepath.Join(dunHome, "config.json"))
	got := dunconfig.LoadConfig()
	if got.Provider != "desktop:corrallm" || got.Model != "qwen3" {
		t.Fatalf("saved: %s", saved)
	}
	if strings.Contains(string(saved), "dund-is-not-running") || strings.Contains(string(saved), "/p/desktop") {
		t.Fatalf("a peer provider's resolved URL was saved: %s", saved)
	}
	if !strings.Contains(string(saved), secret) {
		t.Fatalf("openrouter's key was lost: %s", saved)
	}
}
