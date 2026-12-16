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

// POST /providers/bless: the host window's Bless and Unbless, the whole
// provider or one model; /host says it after.
func TestBlessRoute(t *testing.T) {
	dunHome := t.TempDir()
	t.Setenv("DUN_HOME", dunHome)
	cfg := `{"providers":[{"name":"oa","url":"https://api.openai.com/v1","key":"sk-x"}],"provider":"oa","url":"https://api.openai.com/v1","key":"sk-x","model":"gpt-x"}`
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
	if c, b := do("GET", "/providers/bless", ""); c != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d %s", c, b)
	}
	if c, b := do("POST", "/providers/bless", `{"provider":"nope","blessed":true}`); c != 404 {
		t.Fatalf("an unknown provider: %d %s", c, b)
	}
	c, b := do("POST", "/providers/bless", `{"provider":"oa","model":"gpt-x","blessed":true}`)
	if c != 200 || !strings.Contains(b, `"blessedModels":["gpt-x"]`) || !strings.Contains(b, "oa/gpt-x: blessed") {
		t.Fatalf("bless a model: %d %s", c, b)
	}
	c, b = do("POST", "/providers/bless", `{"provider":"oa","blessed":true}`)
	if c != 200 || !strings.Contains(b, `"blessed":true`) {
		t.Fatalf("bless the provider: %d %s", c, b)
	}
	if _, b := do("GET", "/host", ""); !strings.Contains(b, `"zdr":"none","blessed":true`) || strings.Contains(b, "sk-x") {
		t.Fatalf("/host: %s", b)
	}
	c, b = do("POST", "/providers/bless", `{"provider":"oa","blessed":false}`)
	if c != 200 || strings.Contains(b, `"blessed":true`) || strings.Contains(b, "blessedModels") {
		t.Fatalf("unbless: %d %s", c, b)
	}
	if p, _ := dunconfig.LoadConfig().Named("oa"); p.Blessed || len(p.BlessedModels) > 0 || p.Key != "sk-x" {
		t.Fatalf("saved: %+v", p)
	}
}
