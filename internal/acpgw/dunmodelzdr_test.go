package acpgw

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// POST /setup-model's blessed (accountZdr, its old name) is the person's
// blessing of the provider (docs/dun-acp.md "The data policy"); a
// re-setup without it keeps what was saved, and the answer says it.
func TestSetupModelBlessed(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "agents.json")
	if err := os.WriteFile(path, []byte(`{"agent_servers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(cfg, "tok", func(string, ...any) {})
	s.Home = t.TempDir()
	hs := httptest.NewServer(s)
	defer func() { hs.Close(); s.Close() }()
	post := func(body string) string {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, hs.URL+"/setup-model", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("status %d", resp.StatusCode)
		}
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	if got := post(`{"url":"https://api.openai.com/v1","model":"gpt-x","accountZdr":true}`); !strings.Contains(got, `"blessed":true`) {
		t.Errorf("answer %s", got)
	}
	p, ok := dunconfig.LoadConfig().ProviderAt("https://api.openai.com/v1")
	if !ok || !p.Blessed || p.AccountZDR {
		t.Fatalf("saved %+v", p)
	}
	post(`{"url":"https://api.openai.com/v1","model":"gpt-y"}`)
	if p, _ := dunconfig.LoadConfig().ProviderAt("https://api.openai.com/v1"); !p.Blessed {
		t.Fatal("a re-setup without blessed lost it")
	}
	post(`{"url":"https://api.openai.com/v1","model":"gpt-y","blessed":false}`)
	if p, _ := dunconfig.LoadConfig().ProviderAt("https://api.openai.com/v1"); p.Blessed {
		t.Fatal("not turned off")
	}
}
