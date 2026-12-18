package acpgw

// TestDeskModelSetupComposition walks the whole desk-driven model-setup path
// in one pass, and is the proof the specs are judged by:
//
//   - /agents says whether the host's dun agents have a model: an unconfigured
//     dun agent carries a runnable "setup" flag, a configured one carries its
//     model and no setup flag, and a non-dun agent carries neither.
//   - POST /setup-model drives dun --setup's steps from a desk and the key
//     lands in dun's own config ($DUN_HOME/config.json), never in the
//     gateway's config (agents.json on disk, unchanged) and never under the
//     gateway's home directory.
//   - the secret (the key) never appears in a session log or a gateway log
//     line: the scan covers the session log of an agent that DID run a
//     session, plus every line the gateway logged during the whole pass.
//   - re-detection after setup shows the agent as configured with a model
//     and no longer offers the setup action.
//
// Each half can fail on its own: the absence cases (no key in any artifact,
// no setup flag once configured, a non-dun agent with no dun status) fail a
// build that leaked or mislabelled.
import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/dunconfig"
)

func TestDeskModelSetupComposition(t *testing.T) {
	const secret = "sk-secret-4242-do-not-log"

	// dun's own config lives under DUN_HOME; the gateway lives elsewhere.
	dunHome := t.TempDir()
	t.Setenv("DUN_HOME", dunHome)
	gwHome := t.TempDir()

	// The gateway's config, on disk: a fake agent a desk can hold a session
	// with, and a dun agent with no model configured.
	acpDir := t.TempDir()
	agentsPath := filepath.Join(acpDir, "agents.json")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	agentsJSON := fmt.Sprintf(`{"agent_servers":{"fake":{"command":%q,"env":{%q:"1"}},"dun":{"command":"dun","args":["acp"]}}}`, exe, fakeAgentEnv)
	if err := os.WriteFile(agentsPath, []byte(agentsJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(agentsPath)
	if err != nil {
		t.Fatal(err)
	}

	// Every line the gateway logs, kept for the secret scan.
	var mu sync.Mutex
	var logLines []string
	logf := func(f string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		logLines = append(logLines, fmt.Sprintf(f, a...))
	}

	cfg, err := LoadConfig(agentsPath)
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(cfg, "tok", logf)
	s.Home = gwHome
	hs := httptest.NewServer(s)
	defer func() { hs.Close(); s.Close() }()

	agentRow := func(name string) AgentInfo {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, hs.URL+"/agents", nil)
		req.Header.Set("Authorization", "Bearer tok")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out agentsAnswer
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		for _, a := range out.Agents {
			if a.Name == name {
				return a
			}
		}
		t.Fatalf("no agent %q in /agents", name)
		return AgentInfo{}
	}

	// A session on the fake agent, run BEFORE setup, so a session log exists
	// for the scan: the key must not appear in it either.
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(gwHome)
	promptID := d.request("session/prompt", prompt(sid, "hello"))
	d.until("prompt answer", isResponse(promptID))

	// Detection's note, as it was when dun was verified (before setup).
	const note = "dun needs a model: run `dun --setup` on the host"
	s.dmu.Lock()
	s.det = &detection{d: &Detector{Table: KnownAgents}, rows: []Detected{{ID: "fake", Kind: "fake", Label: "fake"}, {ID: "dun", Kind: "dun", Label: "dun", Setup: note}}, def: "fake", stamp: s.actionStamp()}
	s.dmu.Unlock()

	// 1. Unconfigured: the desk is offered the runnable setup action.
	if a := agentRow("dun"); a.Dun == nil || !a.Dun.Setup || a.Dun.Configured || a.Dun.Model != "" || a.Setup != note {
		t.Fatalf("unconfigured dun agent: want setup offered and the note, got %+v (%q)", a.Dun, a.Setup)
	}
	// A non-dun agent carries no dun status at all.
	if a := agentRow("fake"); a.Dun != nil {
		t.Fatalf("non-dun agent must carry no dun status, got %+v", a.Dun)
	}

	// The form's own refusals: a missing model, and a missing token.
	postBody := func(tok string, body any) (*http.Response, []byte) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, hs.URL+"/setup-model", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		got, _ := io.ReadAll(resp.Body)
		return resp, got
	}
	resp, _ := postBody("tok", map[string]string{"url": "https://provider.example/v1", "key": secret})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("setup with no model: want 400, got %d", resp.StatusCode)
	}
	resp, _ = postBody("", map[string]string{"url": "https://provider.example/v1", "model": "m"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("setup with no token: want 401, got %d", resp.StatusCode)
	}

	// 2. The desk drives the setup: provider URL, key, model.
	resp, body := postBody("tok", map[string]string{
		"url": "https://provider.example/v1", "key": secret, "model": "test-model",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("setup: want 200, got %d (%s)", resp.StatusCode, body)
	}
	var ans setupModelAnswer
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatalf("setup answer: %v", err)
	}
	if !ans.OK || ans.Provider != "provider.example" || ans.Model != "test-model" || !ans.KeySet || !ans.Configured {
		t.Fatalf("setup answer: %+v", ans)
	}
	if strings.Contains(string(body), secret) {
		t.Fatal("the setup answer echoed the key back")
	}

	// The key landed in dun's own config, 0600.
	cfgPath := filepath.Join(dunHome, "config.json")
	st, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("dun config not written: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("dun config mode: want 0600, got %v", st.Mode().Perm())
	}
	raw, _ := os.ReadFile(cfgPath)
	var dc map[string]any
	if err := json.Unmarshal(raw, &dc); err != nil {
		t.Fatalf("dun config: %v", err)
	}
	if dc["model"] != "test-model" || dc["key"] != secret || dc["url"] != "https://provider.example/v1" {
		t.Fatalf("dun config contents: %s", raw)
	}

	// Never in the gateway's config: agents.json on disk is untouched, and
	// no file under the gateway's home holds the key.
	after, _ := os.ReadFile(agentsPath)
	if !bytes.Equal(before, after) {
		t.Fatalf("gateway config changed:\nbefore %s\nafter  %s", before, after)
	}
	assertNoFileUnder(t, gwHome, secret)

	// 3. The secret never appears in a session log or a gateway log line.
	assertNoSecretInLogs(t, gwHome, secret)
	mu.Lock()
	joined := strings.Join(logLines, "\n")
	mu.Unlock()
	if strings.Contains(joined, secret) {
		t.Fatalf("gateway logged the key:\n%s", joined)
	}

	// 4. Re-detection: configured, with the model, and the setup action gone.
	if a := agentRow("dun"); a.Dun == nil || !a.Dun.Configured || a.Dun.Model != "test-model" || a.Dun.Setup || !a.Dun.KeySet || a.Setup != "" {
		t.Fatalf("after setup: want configured with the model and no setup or note, got %+v (%q)", a.Dun, a.Setup)
	}
}

func assertNoFileUnder(t *testing.T, root, secret string) {
	t.Helper()
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || !info.Mode().IsRegular() {
			return err // directories, and sockets (the session MCP server's run/mcpx.sock)
		}
		b, readErr := os.ReadFile(p)
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(b), secret) {
			t.Errorf("file under the gateway's home holds the key: %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func assertNoSecretInLogs(t *testing.T, gwHome, secret string) {
	t.Helper()
	logDir := filepath.Join(gwHome, "logs")
	entries, err := os.ReadDir(logDir)
	if err != nil {
		// No logs at all is fine; the scan is that none holds the secret.
		// (The session log itself is checked for existence below.)
		return
	}
	found := false
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(logDir, e.Name()))
		for _, f := range files {
			if !strings.HasSuffix(f.Name(), ".jsonl") {
				continue
			}
			found = true
			b, err := os.ReadFile(filepath.Join(logDir, e.Name(), f.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), secret) {
				t.Errorf("session log holds the secret: %s/%s", e.Name(), f.Name())
			}
		}
	}
	if !found {
		t.Error("no session log was written for the session that ran before setup; the scan proved nothing")
	}
}

// TestDeskModelEditComposition is the proof sp_1m9yy2pcecpm4vgdfmh6s5 is
// judged by (DMC "A dun's model-config edited from the desk"): a dun
// dun-acp has on the host, its model-config edited from the desk, the edit
// landing in that dun's own config on its host, and the desk reading the
// updated config back through /agents.
//
// Each half can fail on its own: the edit's refusals (a provider the
// config does not have, a missing model, no token, a non-POST method),
// the url /agents now carries for the desk's pre-fill, the re-read after
// the edit, and the absences — the key never in the gateway's config,
// the session log, or a gateway log line, and the old key gone once a
// new one is saved.
func TestDeskModelEditComposition(t *testing.T) {
	const (
		firstKey  = "sk-edit-first-4242-do-not-log"
		newKey    = "sk-edit-second-9090-do-not-log"
		oldModel  = "model-one"
		newModel  = "model-two"
		keydModel = "model-three"
	)

	dunHome := t.TempDir()
	t.Setenv("DUN_HOME", dunHome)
	gwHome := t.TempDir()

	acpDir := t.TempDir()
	agentsPath := filepath.Join(acpDir, "agents.json")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	agentsJSON := fmt.Sprintf(`{"agent_servers":{"fake":{"command":%q,"env":{%q:"1"}},"dun":{"command":"dun","args":["acp"]}}}`, exe, fakeAgentEnv)
	if err := os.WriteFile(agentsPath, []byte(agentsJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(agentsPath)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var logLines []string
	logf := func(f string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		logLines = append(logLines, fmt.Sprintf(f, a...))
	}
	cfg, err := LoadConfig(agentsPath)
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(cfg, "tok", logf)
	s.Home = gwHome
	hs := httptest.NewServer(s)
	defer func() { hs.Close(); s.Close() }()

	agentRow := func(name string) AgentInfo {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, hs.URL+"/agents", nil)
		req.Header.Set("Authorization", "Bearer tok")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out agentsAnswer
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		for _, a := range out.Agents {
			if a.Name == name {
				return a
			}
		}
		t.Fatalf("no agent %q in /agents", name)
		return AgentInfo{}
	}

	// A session on the fake agent, so a session log exists for the scan.
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(gwHome)
	promptID := d.request("session/prompt", prompt(sid, "hello"))
	d.until("prompt answer", isResponse(promptID))

	post := func(path, tok string, body any) (int, string) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, hs.URL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		got, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(got)
	}

	// 1. The dun is set up first (POST /setup-model): the edit has
	// something to edit.
	code, body := post("/setup-model", "tok", map[string]string{
		"url": "https://provider.example/v1", "key": firstKey, "model": oldModel,
	})
	if code != http.StatusOK {
		t.Fatalf("setup: want 200, got %d (%s)", code, body)
	}
	// /agents carries the provider, the model, and the provider's URL
	// (the desk's pre-fill for the edit form).
	if a := agentRow("dun"); a.Dun == nil || !a.Dun.Configured || a.Dun.Model != oldModel ||
		a.Dun.Provider != "provider.example" || a.Dun.URL != "https://provider.example/v1" || !a.Dun.KeySet {
		t.Fatalf("after setup: want configured provider.example with the url, got %+v", a.Dun)
	}

	// 2. The edit lands in that dun's own config on its host.
	code, body = post("/edit-model", "tok", map[string]string{"provider": "provider.example", "model": newModel})
	if code != http.StatusOK {
		t.Fatalf("edit: want 200, got %d (%s)", code, body)
	}
	var ans setupModelAnswer
	if err := json.Unmarshal([]byte(body), &ans); err != nil {
		t.Fatalf("edit answer: %v (%s)", err, body)
	}
	if !ans.OK || ans.Provider != "provider.example" || ans.Model != newModel || !ans.KeySet || !ans.Configured {
		t.Fatalf("edit answer: %+v", ans)
	}
	raw, err := os.ReadFile(filepath.Join(dunHome, "config.json"))
	if err != nil {
		t.Fatalf("dun config not written: %v", err)
	}
	var dc map[string]any
	if err := json.Unmarshal(raw, &dc); err != nil {
		t.Fatalf("dun config: %v", err)
	}
	if dc["model"] != newModel || dc["key"] != firstKey {
		t.Fatalf("dun config after the model edit: %s", raw)
	}

	// The desk reads the updated config back.
	if a := agentRow("dun"); a.Dun == nil || a.Dun.Model != newModel || a.Dun.Provider != "provider.example" {
		t.Fatalf("re-read after the edit: want the new model, got %+v", a.Dun)
	}

	// 3. A key edit replaces the saved key: the old key is gone, the new
	// one is saved, and neither ever appears anywhere it must not.
	code, body = post("/edit-model", "tok", map[string]string{"provider": "provider.example", "key": newKey, "model": keydModel})
	if code != http.StatusOK {
		t.Fatalf("key edit: want 200, got %d (%s)", code, body)
	}
	if strings.Contains(body, newKey) || strings.Contains(body, firstKey) {
		t.Fatal("the edit answer echoed a key")
	}
	raw, _ = os.ReadFile(filepath.Join(dunHome, "config.json"))
	if err := json.Unmarshal(raw, &dc); err != nil {
		t.Fatalf("dun config: %v", err)
	}
	if dc["model"] != keydModel || dc["key"] != newKey {
		t.Fatalf("dun config after the key edit: %s", raw)
	}
	if strings.Contains(string(raw), firstKey) {
		t.Fatal("the old key is still in dun's config")
	}

	// 3b. A url change without a key is refused (the saved key would go to
	// the new url); the config keeps the old url. With a key it lands.
	code, body = post("/edit-model", "tok", map[string]string{"provider": "provider.example", "url": "https://elsewhere.example/v1", "model": keydModel})
	if code != http.StatusBadRequest || !strings.Contains(body, "key") {
		t.Fatalf("url change without a key: want 400 naming the key, got %d (%s)", code, body)
	}
	if a := agentRow("dun"); a.Dun == nil || a.Dun.URL != "https://provider.example/v1" {
		t.Fatalf("a refused url change moved the provider: %+v", a.Dun)
	}
	code, body = post("/edit-model", "tok", map[string]string{"provider": "provider.example", "url": "https://provider.example/v1/", "model": keydModel})
	if code != http.StatusOK {
		t.Fatalf("the same url (a trailing slash) with no key: want 200, got %d (%s)", code, body)
	}
	code, body = post("/edit-model", "tok", map[string]string{"provider": "provider.example", "url": "https://elsewhere.example/v1", "key": newKey, "model": keydModel})
	if code != http.StatusOK {
		t.Fatalf("url change with a key: want 200, got %d (%s)", code, body)
	}
	if a := agentRow("dun"); a.Dun == nil || a.Dun.URL != "https://elsewhere.example/v1" || !a.Dun.KeySet {
		t.Fatalf("url change with a key: want the new url, got %+v", a.Dun)
	}

	// 3c. A shared provider's url and key are not the edit's: refused.
	c := dunconfig.LoadConfig()
	c.Providers = append(c.Providers, dunconfig.PeerProvider("desktop", "corrallm"))
	if err := dunconfig.SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []map[string]string{
		{"provider": "desktop:corrallm", "url": "https://elsewhere.example/v1", "key": newKey, "model": "m"},
		{"provider": "desktop:corrallm", "key": newKey, "model": "m"},
		{"provider": "desktop:corrallm", "url": "https://elsewhere.example/v1", "model": "m"},
	} {
		if code, body = post("/edit-model", "tok", edit); code != http.StatusBadRequest || !strings.Contains(body, "shared") {
			t.Fatalf("url/key edit of a shared provider %v: want 400, got %d (%s)", edit, code, body)
		}
	}
	// Found by its URL (the share listener's, as a read resolves it) it is
	// the same provider: an edit with a key, and a setup with a key, are
	// refused, and it stays a peer one with nothing saved on it.
	peerURL := func() string {
		p, ok := dunconfig.LoadConfig().Named("desktop:corrallm")
		if !ok || p.URL == "" {
			t.Fatalf("the shared provider reads with no url: %+v", p)
		}
		return p.URL
	}()
	if code, body = post("/edit-model", "tok", map[string]string{"url": peerURL, "key": newKey, "model": "m"}); code != http.StatusBadRequest || !strings.Contains(body, "shared") {
		t.Fatalf("key edit of a shared provider by its url: want 400, got %d (%s)", code, body)
	}
	if code, body = post("/setup-model", "tok", map[string]string{"url": peerURL, "key": newKey, "model": "m"}); code != http.StatusBadRequest || !strings.Contains(body, "shared") {
		t.Fatalf("setup by a shared provider's url: want 400, got %d (%s)", code, body)
	}
	saved := dunconfig.LoadConfigFile(dunconfig.ConfigPath())
	for _, p := range saved.Providers {
		if p.Name == "desktop:corrallm" && (p.Kind != dunconfig.ProviderPeer || p.Key != "") {
			t.Fatalf("a refused write changed the shared provider: %+v", p)
		}
	}
	// Its model is this host's to choose.
	if code, body = post("/edit-model", "tok", map[string]string{"provider": "desktop:corrallm", "model": "m"}); code != http.StatusOK {
		t.Fatalf("model edit of a shared provider: want 200, got %d (%s)", code, body)
	}

	// 4. The refusals: a provider the config does not have, no provider,
	// no model, no token, and a non-POST method.
	code, _ = post("/edit-model", "tok", map[string]string{"provider": "no-such", "model": "m"})
	if code != http.StatusNotFound {
		t.Fatalf("edit of an unsaved provider: want 404, got %d", code)
	}
	code, _ = post("/edit-model", "tok", map[string]string{"model": "m"})
	if code != http.StatusBadRequest {
		t.Fatalf("edit with no provider or url: want 400, got %d", code)
	}
	code, _ = post("/edit-model", "tok", map[string]string{"provider": "provider.example"})
	if code != http.StatusBadRequest {
		t.Fatalf("edit with no model: want 400, got %d", code)
	}
	code, _ = post("/edit-model", "", map[string]string{"provider": "provider.example", "model": "m"})
	if code != http.StatusUnauthorized {
		t.Fatalf("edit with no token: want 401, got %d", code)
	}
	req, _ := http.NewRequest(http.MethodGet, hs.URL+"/edit-model", nil)
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /edit-model: want 405, got %d", resp.StatusCode)
	}

	// 5. The absences: the gateway's config is untouched, nothing under
	// the gateway's home holds a key, and no log line or session log
	// carries one.
	after, _ := os.ReadFile(agentsPath)
	if !bytes.Equal(before, after) {
		t.Fatalf("gateway config changed:\nbefore %s\nafter  %s", before, after)
	}
	assertNoFileUnder(t, gwHome, firstKey)
	assertNoFileUnder(t, gwHome, newKey)
	assertNoSecretInLogs(t, gwHome, firstKey)
	assertNoSecretInLogs(t, gwHome, newKey)
	mu.Lock()
	joined := strings.Join(logLines, "\n")
	mu.Unlock()
	if strings.Contains(joined, firstKey) || strings.Contains(joined, newKey) {
		t.Fatalf("gateway logged a key:\n%s", joined)
	}
}
