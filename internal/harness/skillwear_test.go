package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/planfile"
)

// skillHome points userHomeDir at a temp home with ~/.claude/skills holding
// md per name, and returns the root.
func skillHome(t *testing.T, skills map[string]string) string {
	t.Helper()
	home := t.TempDir()
	old := userHomeDir
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = old })
	root := filepath.Join(home, ".claude", "skills")
	for name, md := range skills {
		writeSkill(t, root, name, md)
	}
	return root
}

// dunctl skill use puts a skill's text into the system prompt, kept beside
// the log so a session started again on it wears it; drop takes it off;
// ls marks the worn; the person is told each time. An off skill and the
// user's own are refused.
func TestSkillWear_UseDropResume(t *testing.T) {
	skillHome(t, map[string]string{
		"tdd":    "---\nname: tdd\ndescription: test first\n---\nWrite the failing test first.",
		"mine":   "---\nname: mine\ndescription: the person's\ndisable-model-invocation: true\n---\nx",
		"hidden": "---\nname: hidden\ndescription: switched off\n---\ny",
	})
	var notes []string
	h, _ := harness(t, func(c *Config) { c.OnSkillNote = func(m string) { notes = append(notes, m) } })
	tok := h.control.token

	out, msg := ctlCall(t, h, tok, "skill.use", map[string]any{"name": "tdd"})
	if msg != "" || !strings.Contains(out, "You wear the skill tdd now") || !strings.Contains(out, "Write the failing test first.") {
		t.Fatalf("use: %q %q", out, msg)
	}
	if !strings.Contains(h.Session.System, `<skill name="tdd">`) || !strings.Contains(h.Session.System, "Write the failing test first.") {
		t.Errorf("system prompt lacks the worn skill:\n%s", h.Session.System)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "wearing the skill tdd") {
		t.Errorf("notes: %q", notes)
	}
	if out, _ := ctlCall(t, h, tok, "skill.ls", nil); !strings.Contains(out, "tdd: test first (worn)") {
		t.Errorf("ls: %q", out)
	}
	if _, msg := ctlCall(t, h, tok, "skill.use", map[string]any{"name": "mine"}); !strings.Contains(msg, "the user's to start") {
		t.Errorf("user-only: %q", msg)
	}
	off := false
	if _, err := h.SetSwitch("skills", "hidden", "session", &off); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, tok, "skill.use", map[string]any{"name": "hidden"}); !strings.Contains(msg, "switched off") {
		t.Errorf("off: %q", msg)
	}

	// A session started again on the same log wears it still.
	b, err := os.ReadFile(h.wornFile())
	if err != nil || !strings.Contains(string(b), `"tdd"`) {
		t.Fatalf("record: %s %v", b, err)
	}
	h.Close()
	h, _ = harness(t, func(c *Config) { c.SessionFile = h.cfg.SessionFile })
	tok = h.control.token
	if got := h.WornSkills(); len(got) != 1 || got[0] != "tdd" || !strings.Contains(h.Session.System, "Write the failing test first.") {
		t.Errorf("resumed: %v\n%s", got, h.Session.System)
	}

	out, msg = ctlCall(t, h, tok, "skill.drop", map[string]any{"name": "tdd"})
	if msg != "" || !strings.Contains(out, "Took off the skill tdd") || strings.Contains(h.Session.System, "<skill name=") {
		t.Errorf("drop: %q %q\n%s", out, msg, h.Session.System)
	}
	if _, err := os.Stat(h.wornFile()); !os.IsNotExist(err) {
		t.Errorf("record kept with nothing worn: %v", err)
	}
	if _, msg := ctlCall(t, h, tok, "skill.drop", map[string]any{"name": "tdd"}); !strings.Contains(msg, "you do not wear the skill tdd") {
		t.Errorf("drop again: %q", msg)
	}
}

// A compaction folds the conversation, not the system prompt: the worn
// skill is in the system prompt the shaper sends after a fold too.
func TestSkillWear_SurvivesRebuild(t *testing.T) {
	skillHome(t, map[string]string{"tdd": "---\nname: tdd\ndescription: test first\n---\nRED GREEN"})
	h, _ := harness(t)
	if _, msg := ctlCall(t, h, h.control.token, "skill.use", map[string]any{"name": "tdd"}); msg != "" {
		t.Fatal(msg)
	}
	h.applyTools() // what a server start or a turn's end does
	if !strings.Contains(h.Session.System, "RED GREEN") {
		t.Errorf("lost on rebuild:\n%s", h.Session.System)
	}
}

// dunctl agent run --skill starts the sub-agent wearing it; an unknown
// skill is refused before any child starts.
func TestSkillWear_AgentRunSkill(t *testing.T) {
	skillHome(t, map[string]string{"tdd": "---\nname: tdd\ndescription: test first\n---\nRED GREEN"})
	var notes []string
	h, _ := harness(t, func(c *Config) { c.OnSkillNote = func(m string) { notes = append(notes, m) } })
	tok := h.control.token
	ctlCall(t, h, tok, "plan.add", map[string]any{"title": "child work", "effort": "low", "agent": "sub", "done_when": "ok"})
	if _, msg := ctlCall(t, h, tok, "agent.run", map[string]any{"step": "1", "skill": []string{"nope"}}); !strings.Contains(msg, `--skill nope: no skill "nope"`) {
		t.Fatalf("unknown skill: %q", msg)
	}
	if h.agentByID(1) != nil {
		t.Fatal("a child started for a refused run")
	}
	out, msg := ctlCall(t, h, tok, "agent.run", map[string]any{"step": "1", "skill": []string{"tdd"}})
	if msg != "" || !strings.Contains(out, "wearing the skill tdd") {
		t.Fatalf("agent run: %q %q", out, msg)
	}
	sa := h.agentByID(1)
	sa.mu.Lock()
	child := sa.h
	sa.mu.Unlock()
	if got := child.WornSkills(); len(got) != 1 || got[0] != "tdd" {
		t.Errorf("child wears %v", got)
	}
	if !strings.Contains(child.Session.System, "RED GREEN") {
		t.Errorf("child's system prompt:\n%s", child.Session.System)
	}
	if len(h.WornSkills()) != 0 {
		t.Errorf("the parent wears %v", h.WornSkills())
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "agent #1 on step 1 wears the skill tdd") {
		t.Errorf("notes: %q", notes)
	}
}

// The person's /skill drop (DropSkill): the skill leaves the system prompt
// and the record, the model is told with its next turn, and no OnSkillNote
// line doubles the answer the person gets.
func TestSkillWear_PersonDrops(t *testing.T) {
	skillHome(t, map[string]string{"tdd": "---\nname: tdd\ndescription: test first\n---\nRED GREEN"})
	var notes []string
	h, _ := harness(t, func(c *Config) {
		c.WearSkills = []string{"tdd"}
		c.OnSkillNote = func(m string) { notes = append(notes, m) }
	})
	if !strings.Contains(h.Session.System, "RED GREEN") {
		t.Fatalf("not worn:\n%s", h.Session.System)
	}
	if _, err := h.DropSkill("nope"); err == nil || !strings.Contains(err.Error(), "does not wear the skill nope (worn: tdd)") {
		t.Errorf("not worn: %v", err)
	}
	out, err := h.DropSkill("tdd")
	if err != nil || !strings.Contains(out, "took off the skill tdd") {
		t.Fatalf("drop: %q %v", out, err)
	}
	if strings.Contains(h.Session.System, "RED GREEN") || len(h.WornSkills()) != 0 {
		t.Errorf("still worn: %v\n%s", h.WornSkills(), h.Session.System)
	}
	if _, err := os.Stat(h.wornFile()); !os.IsNotExist(err) {
		t.Errorf("record kept: %v", err)
	}
	if len(notes) != 0 {
		t.Errorf("notes: %q", notes)
	}
	h.noteMu.Lock()
	told := false
	for _, q := range h.queue {
		told = told || strings.Contains(q.text, "The user took off the skill tdd")
	}
	h.noteMu.Unlock()
	if !told {
		t.Error("the model is not told")
	}
	if _, err := h.DropSkill("tdd"); err == nil || !strings.Contains(err.Error(), "wears no skill") {
		t.Errorf("drop again: %v", err)
	}
}

// A plan step's skills field: dunctl plan add refuses a skill that is not
// in reach or is off, writes the field it takes, and dunctl plan go starts
// the step's sub-agent wearing them.
func TestSkillWear_PlanStepSkills(t *testing.T) {
	skillHome(t, map[string]string{
		"tdd":    "---\nname: tdd\ndescription: test first\n---\nRED GREEN",
		"hidden": "---\nname: hidden\ndescription: switched off\n---\ny",
	})
	h, _ := harness(t)
	tok := h.control.token
	off := false
	if _, err := h.SetSwitch("skills", "hidden", "session", &off); err != nil {
		t.Fatal(err)
	}
	add := func(skills ...string) string {
		_, msg := ctlCall(t, h, tok, "plan.add", map[string]any{"title": "child work", "effort": "low", "agent": "sub", "done_when": "ok", "skills": skills})
		return msg
	}
	if msg := add("nope"); !strings.Contains(msg, `skills: no skill "nope"`) {
		t.Errorf("unknown: %q", msg)
	}
	if msg := add("hidden"); !strings.Contains(msg, "skills: the skill hidden is switched off") {
		t.Errorf("off: %q", msg)
	}
	if n := len(h.currentPlan().Nodes); n != 0 {
		t.Fatalf("a refused step was added: %d", n)
	}
	if msg := add("tdd", " tdd"); msg != "" {
		t.Fatalf("add: %q", msg)
	}
	if sec := planfile.Section(h.currentPlan(), "1"); !strings.Contains(sec, "\nskills: tdd\n") {
		t.Errorf("section:\n%s", sec)
	}
	if out, _ := ctlCall(t, h, tok, "plan.go", map[string]any{"dry": true}); !strings.Contains(out, "wearing tdd") {
		t.Errorf("go --dry: %q", out)
	}
	out, msg := ctlCall(t, h, tok, "plan.go", nil)
	if msg != "" || !strings.Contains(out, "wearing the skill tdd") {
		t.Fatalf("go: %q %q", out, msg)
	}
	sa := h.agentByID(1)
	sa.mu.Lock()
	child := sa.h
	sa.mu.Unlock()
	if got := child.WornSkills(); len(got) != 1 || got[0] != "tdd" || !strings.Contains(child.Session.System, "RED GREEN") {
		t.Errorf("child wears %v", got)
	}
}

// A skills field written in the file (an import, an edit) is not refused:
// the Plan check warns, and agent run --step refuses the step until it is
// fixed.
func TestSkillWear_PlanStepSkillsInFile(t *testing.T) {
	skillHome(t, map[string]string{"tdd": "---\nname: tdd\ndescription: test first\n---\nRED GREEN"})
	h, _ := harness(t)
	out, err := h.PlanImport("# Plan: g\n\n## 1 [ ] child work\neffort: low · agent: sub · skills: tdd, nope\ndone when: `true`\n", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `step 1: skills: nope: no skill "nope"`) {
		t.Errorf("import: %q", out)
	}
	_, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"})
	if !strings.Contains(msg, `step 1's skills: nope: no skill "nope"`) {
		t.Errorf("agent run: %q", msg)
	}
	if h.agentByID(1) != nil {
		t.Error("a child started")
	}
}
