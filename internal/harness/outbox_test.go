package harness

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/outbox"
	"github.com/iodesystems/dun/internal/plansvc"
)

// fakeCaller records the calls that got past the gate.
type fakeCaller struct {
	mu    sync.Mutex
	calls []map[string]any
}

func (f *fakeCaller) CallTool(_ context.Context, _, _ string, args map[string]any) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, args)
	return "sent", nil
}

func (f *fakeCaller) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// dun's own engine runs the publish gate on its MCP calls while the
// outbox is on: the approval comes in the answer's control, a publishing
// call goes on only with its id and its approved text, once, the id taken
// out; a tool no rule names that reads as publishing gets a nudge.
func TestOutbox_EngineGate(t *testing.T) {
	link := &askLink{}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true; c.Outbox = true })
	if _, err := h.PlanImport(askPlan, "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := askOn(t, h, "1", "Send to #eng?", ""); err != nil {
		t.Fatal(err)
	}
	f := &fakeCaller{}
	c := gatedCaller{h: h, inner: f}
	ctx := context.Background()
	post := func(args map[string]any) (string, error) { return c.CallTool(ctx, "slack", "slack_post_message", args) }

	if _, err := post(map[string]any{"channel": "#eng", "text": "hi all"}); err == nil || !strings.Contains(err.Error(), "Make an outbox item") || f.n() != 0 {
		t.Fatalf("no item: %v (%d sent)", err, f.n())
	}
	out := h.PlanAnswerCmd(`{"step":"1","line":"(asked \"Send to #eng?\"): you approved outbox item ob-pa1-abc for #eng.",` +
		`"outbox":{"id":"ob-pa1-abc","mode":"text","to":"#eng","text":"hi all","rev":1}}`)
	if !strings.Contains(out, "answered") {
		t.Fatalf("answer: %q", out)
	}
	if _, err := post(map[string]any{"channel": "#eng", "text": "hello", outbox.Arg: "ob-pa1-abc"}); err == nil || !strings.Contains(err.Error(), "not outbox item") {
		t.Fatalf("other words: %v", err)
	}
	if got, err := post(map[string]any{"channel": "#eng", "text": "hi all", outbox.Arg: "ob-pa1-abc"}); err != nil || got != "sent" {
		t.Fatalf("approved: %q %v", got, err)
	}
	if _, ok := f.calls[0][outbox.Arg]; ok || f.calls[0]["text"] != "hi all" {
		t.Fatalf("the server got: %v", f.calls[0])
	}
	if _, err := post(map[string]any{"channel": "#eng", "text": "hi all", outbox.Arg: "ob-pa1-abc"}); err == nil || !strings.Contains(err.Error(), "published already") {
		t.Fatalf("twice: %v", err)
	}
	// The record survives the engine: it is the session's file.
	if _, err := os.Stat(h.planDir() + "/" + outboxName); err != nil {
		t.Fatal(err)
	}
	if got, err := c.CallTool(ctx, "chat", "send_message", map[string]any{"text": "x"}); err != nil || !strings.Contains(got, "sent\n\noutbox: send_message on chat may publish") {
		t.Fatalf("a nudge: %q %v", got, err)
	}
	if sys := h.system(); !strings.Contains(sys, "The outbox is on for this session") || !strings.Contains(sys, "_outbox argument") {
		t.Fatalf("the prompt's section: %s", h.system())
	}
}

// With the outbox off, neither the section nor the gate: a publishing
// call goes on, the item's id (if any) taken out.
func TestOutbox_EngineOff(t *testing.T) {
	h, _ := harness(t)
	f := &fakeCaller{}
	c := gatedCaller{h: h, inner: f}
	if got, err := c.CallTool(context.Background(), "slack", "slack_post_message", map[string]any{"text": "hi", outbox.Arg: "x"}); err != nil || got != "sent" {
		t.Fatalf("off: %q %v", got, err)
	}
	if _, ok := f.calls[0][outbox.Arg]; ok {
		t.Fatalf("the id went on: %v", f.calls[0])
	}
	if strings.Contains(h.system(), "outbox") {
		t.Fatalf("the prompt names the outbox while it is off: %s", h.system())
	}
	if strings.Contains(plansvc.Strategies, "outbox") || strings.Contains(plansvc.OwnerStrategies, "outbox") {
		t.Fatal("the strategies name the outbox whatever the setting")
	}
}

// The setting is kept in the session's meta: a new session takes what was
// asked; a resume keeps its own and says so when another was asked; a
// meta from before the toggle takes it.
func TestOutboxFor_FixedPerSession(t *testing.T) {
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
