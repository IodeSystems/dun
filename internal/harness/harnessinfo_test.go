package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// What dun is, three ways: the session tool, the file dun session info
// reads, and the system prompt's line (USER 2026-10-27).
func TestHarnessInfo(t *testing.T) {
	testHome(t)
	testTmp(t)
	ws := t.TempDir()
	sf := filepath.Join(t.TempDir(), "20261027-101500.jsonl")
	h := &Harness{cfg: Config{Workspace: ws, SessionFile: sf, Version: "v0.1.3",
		Provider: "openrouter", Endpoint: Endpoint{Model: "deepseek/x"}, Exec: &HostShell{Dir: ws}}}
	h.effort.Store(EffortHigh)
	in := h.HarnessInfo()
	if in.Name != "dun" || in.Icon != "👷" || in.SessionID != "20261027-101500" || in.Version != "v0.1.3" ||
		in.Model != "deepseek/x" || in.Provider != "openrouter" || in.Effort != "high" || in.Workspace != ws || in.Context == nil {
		t.Errorf("info: %+v", in)
	}
	// The line names the env var, not the path: no session id in the system
	// prompt (the same text in every session, for the cache).
	line := h.identityLine()
	if !strings.Contains(line, "$DUN_HARNESS") || strings.Contains(line, "20261027") {
		t.Errorf("identity line: %s", line)
	}
	// "You are dun" is said once, in the prompt's head.
	if strings.Contains(line, "You are dun") {
		t.Errorf("identity said twice: %q", line)
	}
	h.writeHarnessInfo()
	b, err := os.ReadFile(HarnessInfoFile(sf))
	if err != nil || !strings.Contains(string(b), `"session_id": "20261027-101500"`) {
		t.Errorf("file: %v %s", err, b)
	}
	// exec reads it through $DUN_HARNESS, as the model would.
	sh := h.withExecEnv(h.cfg.Exec).(*HostShell)
	defer sh.Close()
	if r := sh.Run(context.Background(), `cat "$DUN_HARNESS"`, nil); !strings.Contains(r.Output, `"session_id": "20261027-101500"`) {
		t.Errorf("cat $DUN_HARNESS: %+v", r)
	}
}

// The record a commit's attribution is read from must be right when read.
// /model use and /login change the saved default; the engine then restarts
// on the same session file, and Start rewrites the record with the new model
// (a running harness's endpoint never changes). /effort rewrites it
// (SetEffort).
func TestHarnessInfo_ModelSwitchLeavesRunningRecordTrue(t *testing.T) {
	var asked []askedFor
	h := startParentOn(t, &scriptRunner{}, &asked)
	sf := h.cfg.SessionFile
	read := func() HarnessInfo {
		var in HarnessInfo
		b, err := os.ReadFile(HarnessInfoFile(sf))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &in); err != nil {
			t.Fatal(err)
		}
		return in
	}
	if in := read(); in.Model != "big" {
		t.Fatalf("model %q", in.Model)
	}
	for _, op := range []dunconfig.ProviderOp{
		{Op: "login", Name: "other", URL: "http://other.test/v1"},
		{Op: "use", Name: "other", Model: "small"},
	} {
		if _, err := dunconfig.ApplyProviderOp(op); err != nil {
			t.Fatal(err)
		}
	}
	if in := read(); in.Model != "big" || h.cfg.Endpoint.Model != "big" {
		t.Errorf("the running session's model changed: record %q, endpoint %q", in.Model, h.cfg.Endpoint.Model)
	}
	if err := h.SetEffort("low"); err != nil { // the scale's low, kept as 1.5
		t.Fatal(err)
	}
	if in := read(); in.Effort != "1.5" {
		t.Errorf("effort after /effort: %q", in.Effort)
	}
	// The restart: a new engine on the same session file, on the new model.
	h.Close()
	h2, err := Start(context.Background(), Config{
		Workspace: h.cfg.Workspace, Servers: []mcpserver.Server{}, Client: &scriptRunner{},
		Endpoint:    Endpoint{URL: "http://other.test/v1", Model: "small"},
		SessionFile: sf,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h2.Close)
	if in := read(); in.Model != "small" || in.Effort != "1.5" {
		t.Errorf("after the restart: model %q effort %q", in.Model, in.Effort)
	}
}
