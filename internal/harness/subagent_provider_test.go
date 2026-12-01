package harness

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// A child may run on another logged-in provider than its parent (USER
// 2026-10-30: the session on the Claude API, its children on smaller models).

type askedFor struct{ provider, model string }

// startParentOn starts a root harness whose ClientFor records what it was
// asked for and builds kid on an endpoint named after the provider.
func startParentOn(t *testing.T, kid *scriptRunner, asked *[]askedFor) *Harness {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	h, err := Start(context.Background(), Config{
		Workspace: dir, Servers: []mcpserver.Server{}, Client: &scriptRunner{},
		Endpoint: Endpoint{URL: "http://claude.test/v1", Model: "big"},
		ClientFor: func(provider, model string) (ChildClient, error) {
			*asked = append(*asked, askedFor{provider, model})
			if provider == "gone" {
				return ChildClient{}, errors.New(`provider "gone" is not logged in`)
			}
			return ChildClient{Runner: kid, Endpoint: Endpoint{URL: "http://" + provider + ".test/v1", Model: model}}, nil
		},
		Providers:   []string{"claude", "local"},
		SessionFile: filepath.Join(dir, "s.jsonl"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}

func TestSubAgent_OnAnotherProvider(t *testing.T) {
	var asked []askedFor
	h := startParentOn(t, &scriptRunner{rounds: []roundFn{textRound("done")}}, &asked)
	sa, err := h.spawnAgent(context.Background(), "say done", "local", "qwen3-8b", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, sa)
	if len(asked) != 1 || asked[0] != (askedFor{"local", "qwen3-8b"}) {
		t.Errorf("ClientFor was asked %v", asked)
	}
	// The child's own endpoint: its window is its model's, not its parent's.
	if e := sa.h.cfg.Endpoint; e.URL != "http://local.test/v1" || e.Model != "qwen3-8b" {
		t.Errorf("child endpoint %+v", e)
	}
	if sa.h.cfg.Provider != "local" || sa.h.cfg.ChildProvider != "local" {
		t.Errorf("child provider %q, its children's %q", sa.h.cfg.Provider, sa.h.cfg.ChildProvider)
	}
	if r := sa.report(); !strings.Contains(r, "on qwen3-8b (local)") {
		t.Errorf("report does not say where it ran: %q", r)
	}
	if got := h.Agents()[0].Model; got != "qwen3-8b (local)" {
		t.Errorf("agents pane shows %q", got)
	}
	// Kept for a resume.
	if rec := loadAgentState(sa.h.cfg.SessionFile); rec.Provider != "local" || rec.Model != "qwen3-8b" {
		t.Errorf("record %+v", rec)
	}
}

// The defaults (--child-model, --child-provider) apply only to a spawn that
// names neither: a model named alone is on the session's provider.
func TestSubAgent_ChildProviderDefault(t *testing.T) {
	var asked []askedFor
	h := startParentOn(t, &scriptRunner{rounds: []roundFn{textRound("a"), textRound("b")}}, &asked)
	h.cfg.ChildProvider, h.cfg.ChildModel = "local", "qwen3-8b"
	a, err := h.spawnAgent(context.Background(), "a", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, a)
	b, err := h.spawnAgent(context.Background(), "b", "", "haiku", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, b)
	want := []askedFor{{"local", "qwen3-8b"}, {"", "haiku"}}
	if len(asked) != 2 || asked[0] != want[0] || asked[1] != want[1] {
		t.Errorf("ClientFor was asked %v, want %v", asked, want)
	}
}

// A child spawned with an effort thinks at that level, keeps it in its
// record, and does not save it: /effort's saved level is every session's.
func TestSubAgent_OwnEffort(t *testing.T) {
	var asked []askedFor
	h := startParentOn(t, &scriptRunner{rounds: []roundFn{textRound("a"), textRound("b")}}, &asked)
	sa, err := h.spawnAgent(context.Background(), "a", "local", "qwen3-8b", "Low-Low", "") // 1.0: low's lowest rung
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, sa)
	if got := sa.h.Effort(); got != EffortLow {
		t.Errorf("child effort %q", got)
	}
	if got := h.Effort(); got != EffortDefault {
		t.Errorf("the parent's effort moved to %q", got)
	}
	if got := LoadEffort(); got != EffortDefault {
		t.Errorf("the child's effort was saved: %q", got)
	}
	if r := sa.report(); !strings.Contains(r, "on qwen3-8b (local), effort low") {
		t.Errorf("report %q", r)
	}
	if rec := loadAgentState(sa.h.cfg.SessionFile); rec.Effort != EffortLow {
		t.Errorf("record %+v", rec)
	}
	// --child-effort is the default; a spawn with none and no default has
	// the saved level.
	h.cfg.ChildEffort = EffortOff
	b, err := h.spawnAgent(context.Background(), "b", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, b)
	if got := b.h.Effort(); got != EffortOff {
		t.Errorf("default child effort %q", got)
	}
	if _, err := h.spawnAgent(context.Background(), "c", "", "", "huge", ""); err == nil || !strings.Contains(err.Error(), "1.0 to 3.9") {
		t.Errorf("bad effort: %v", err)
	}
	// A provider level is no effort here (USER 2026-12-01: the scale only).
	if _, err := h.spawnAgent(context.Background(), "c", "", "", "xhigh", ""); err == nil || !strings.Contains(err.Error(), "is a provider level") {
		t.Errorf("raw level: %v", err)
	}
}
