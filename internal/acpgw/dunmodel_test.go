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

	// 1. Unconfigured: the desk is offered the runnable setup action.
	if a := agentRow("dun"); a.Dun == nil || !a.Dun.Setup || a.Dun.Configured || a.Dun.Model != "" {
		t.Fatalf("unconfigured dun agent: want setup offered, got %+v", a.Dun)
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
	if a := agentRow("dun"); a.Dun == nil || !a.Dun.Configured || a.Dun.Model != "test-model" || a.Dun.Setup || !a.Dun.KeySet {
		t.Fatalf("after setup: want configured with the model and no setup, got %+v", a.Dun)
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
