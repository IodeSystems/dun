package acpgw

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dun_subproject for a dun caller (docs/notes/stream-children.md, phase
// d): the folder is made and registered, no session is started, and the
// answer is the lines of a step of the caller's plan that hands it to an
// owner there: delegate: spawn, folder:, the prompt and the startup the
// owner follows first. start: true starts the session as before; another
// agent's caller gets the session as before (TestSubprojectRecordsItsStarter).
func TestSubprojectAnswersADunCallerWithItsStepsLines(t *testing.T) {
	s, hs, home := projectsServer(t)
	work := filepath.Join(home, "work")
	mkdirs(t, work)
	agents := "# work\n\n## Subprojects\n\n### Startup\nMake a git worktree on branch goal/{slug} in {path}.\n"
	if err := os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte(agents), 0o644); err != nil {
		t.Fatal(err)
	}
	projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": work})
	d := dial(t, hs)
	d.init()
	starter := d.newSessionIn(work)
	a := s.agents["fake"]
	dunIs := func(v bool) {
		a.mu.Lock()
		c := a.config()
		c.Dun = &v
		a.cfg.Store(&c)
		a.mu.Unlock()
	}
	sessions := func() int {
		a.mu.Lock()
		defer a.mu.Unlock()
		return len(a.sessions)
	}
	dunIs(true)
	ctx := context.Background()
	b := mcpBinding{agent: "fake", sid: starter}
	before := sessions()

	out, _ := s.projectTool(ctx, b, "dun_subproject", json.RawMessage(`{"prompt":"Fix the plus sign in signup","slug":"plus","for":"3"}`))
	text := answerText(out)
	path := filepath.Join(work, "plus")
	for _, want := range []string{
		"made " + path, "no session started", "step 3 of your plan ($DUN_PLAN)",
		"\ndelegate: spawn\nfolder: " + path + "\n", "\nFix the plus sign in signup\n",
		"Startup of this subproject, from " + filepath.Join(work, "AGENTS.md"), "Make a git worktree on branch goal/plus in " + path + ".",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the answer has no %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "started with the prompt") || sessions() != before {
		t.Errorf("a session started: %d sessions, was %d:\n%s", sessions(), before, text)
	}
	if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
		t.Errorf("the folder: %v", err)
	}
	f := s.projects.load()
	if e := f.find(path); e == nil || e.StartedBy != "fake:"+starter || len(e.Sessions) != 0 {
		t.Errorf("projects.json entry: %+v", e)
	}
	// With no step named, a new one.
	out, _ = s.projectTool(ctx, b, "dun_subproject", json.RawMessage(`{"prompt":"Another fix","slug":"other"}`))
	if text := answerText(out); !strings.Contains(text, "a new step of your plan ($DUN_PLAN)") {
		t.Errorf("no step named:\n%s", text)
	}

	// Upgrade: an engine that asks for the session (start: true) gets it, as before.
	out, _ = s.projectTool(ctx, b, "dun_subproject", json.RawMessage(`{"prompt":"echo started","slug":"started","start":true}`))
	if text := answerText(out); !strings.Contains(text, "started with the prompt") || strings.Contains(text, "delegate: spawn") {
		t.Errorf("start true:\n%s", text)
	}

	// Another agent's caller: the session, as before, and no step's lines.
	dunIs(false)
	out, _ = s.projectTool(ctx, b, "dun_subproject", json.RawMessage(`{"prompt":"echo not dun","slug":"notdun"}`))
	if text := answerText(out); !strings.Contains(text, "started with the prompt") || strings.Contains(text, "delegate: spawn") {
		t.Errorf("a non-dun caller:\n%s", text)
	}
}

// answerText is a tool answer's text, as the caller reads it.
func answerText(out any) string {
	var r struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	_ = json.Unmarshal([]byte(toolTextOf(out)), &r)
	if len(r.Content) == 0 {
		return toolTextOf(out)
	}
	return r.Content[0].Text
}
