package harness

import (
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/plansvc"
)

// With the outbox on, the prompt carries its rule, which points at
// propose; off, nothing names it.
func TestOutbox_PromptRule(t *testing.T) {
	h, _ := harness(t, func(c *Config) { c.Outbox = true })
	if sys := h.system(); !strings.Contains(sys, "The outbox is on for this session") || !strings.Contains(sys, "dunctl propose") ||
		strings.Contains(sys, "_outbox") {
		t.Fatalf("the prompt's section: %s", sys)
	}
	off, _ := harness(t)
	if strings.Contains(off.system(), "outbox") {
		t.Fatalf("the prompt names the outbox while it is off: %s", off.system())
	}
	if strings.Contains(plansvc.Strategies, "outbox") || strings.Contains(plansvc.OwnerStrategies, "outbox") {
		t.Fatal("the strategies name the outbox whatever the setting")
	}
}

// The setting is kept in the session's meta: a new session takes what was
// asked; a resume keeps its own and says so when another was asked; a
// meta from before the toggle takes it.
func TestOutboxFor_FixedPerSession(t *testing.T) {
	parallel(t)
	testHome(t)
	root := t.TempDir()
	file, id := NewSessionFile(root)
	if on, note, err := OutboxFor(root, id, file, true, true); err != nil || !on || note != "" {
		t.Fatalf("new: %v %q %v", on, note, err)
	}
	if err := os.WriteFile(file, []byte(`{"x":1}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if on, note, err := OutboxFor(root, id, file, false, false); err != nil || !on || note != "" {
		t.Fatalf("resume: %v %q %v", on, note, err)
	}
	if on, note, err := OutboxFor(root, id, file, false, true); err != nil || !on || !strings.Contains(note, "not applied") {
		t.Fatalf("resume, other asked: %v %q %v", on, note, err)
	}
	f2, id2 := NewSessionFile(root)
	_ = os.WriteFile(f2, []byte(`{"x":1}`+"\n"), 0o600)
	if on, _, err := OutboxFor(root, id2, f2, false, false); err != nil || on || LoadSessionMeta(root, id2).Outbox == nil {
		t.Fatalf("an old meta: %v %v", on, err)
	}
	for _, c := range []struct {
		set       bool
		flag, env string
		conf      *bool
		on, asked bool
		bad       bool
	}{
		{set: true, flag: "on", on: true, asked: true},
		{set: true, flag: "maybe", bad: true},
		{env: "off", asked: true},
		{env: "1", on: true, asked: true},
		{conf: ptr(true), on: true},
		{},
	} {
		on, asked, err := OutboxWanted(c.set, c.flag, c.env, c.conf)
		if (err != nil) != c.bad || (!c.bad && (on != c.on || asked != c.asked)) {
			t.Errorf("%+v: %v %v %v", c, on, asked, err)
		}
	}
}
