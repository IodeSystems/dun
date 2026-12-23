package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/testwait"
)

// asides are what h's model has queued to read when it next runs, quietly.
func asides(h *Harness) []string {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	var out []string
	for _, q := range h.queue {
		if q.kind == queuedAside {
			out = append(out, q.text)
		}
	}
	return out
}

// Carl 2026-12-21: a file or link a message named is an item the person
// can discuss. One sub-agent per item, keyed item:<ref> and kept in its
// record; a produced item's brief lets it edit in place, a referenced
// item's stages any change as a proposal.
func TestDiscussItem_OnePerItemByKind(t *testing.T) {
	parallel(t)
	h, _ := proposeHarness(t)
	if r, err := h.DiscussItem("item:mockups/home.html", "", false); err != nil || r.Agent != 0 {
		t.Fatalf("a lookup with none: %+v %v", r, err)
	}
	r1, err := h.DiscussItem("item:mockups/home.html", `{"kind":"wrote"}`, true)
	if err != nil || r1.Agent == 0 || !r1.Started {
		t.Fatalf("discuss: %+v %v", r1, err)
	}
	if again, _ := h.DiscussItem("item:mockups/home.html", "", true); again.Agent != r1.Agent || again.Started {
		t.Fatalf("the same item again: %+v", again)
	}
	r2, err := h.DiscussItem("item:docs/design.md", `{"kind":"refers"}`, true)
	if err != nil || r2.Agent == r1.Agent {
		t.Fatalf("another item: %+v %v", r2, err)
	}
	if _, err := h.DiscussItem("item: ", "", true); err == nil {
		t.Fatal("an item with no ref was discussed")
	}
	wrote, refers := h.agentByID(r1.Agent), h.agentByID(r2.Agent)
	if !strings.Contains(wrote.prompt, "change it in place") || strings.Contains(wrote.prompt, "you never edit it") {
		t.Errorf("a produced item's brief:\n%s", wrote.prompt)
	}
	if !strings.Contains(refers.prompt, "you never edit it") || !strings.Contains(refers.prompt, "dunctl propose") {
		t.Errorf("a referenced item's brief:\n%s", refers.prompt)
	}
	testwait.Until(t, "the first runs", 0, func() bool { return idleNow(wrote) && idleNow(refers) })
	if rec := loadAgentState(wrote.transcript()); rec.Discuss != "item:mockups/home.html" {
		t.Fatalf("the record: %+v", rec)
	}
	// A referenced item's change goes to the parent as a proposal to make.
	child := refers.harness()
	out, msg := proposeCall(t, child, child.control.token, map[string]any{"name": "docs/design.md", "text": "new words",
		"use": "the design doc, changed", "why": "the person asked", "tldr": "a sentence on mockups", "risks": "none"})
	if msg != "" || !strings.Contains(out, "Sent to your parent") {
		t.Fatalf("propose: %q %q", out, msg)
	}
	if n := notices(h); len(n) != 1 || !strings.Contains(n[0], "change to docs/design.md, which you did not write") {
		t.Fatalf("the parent's notice: %q", n)
	}
}

// Carl 2026-12-21: "parents get notified when their assets are
// modified". A discussion's run that changed its item tells the owner
// what changed, by whom and why: waking it when the item's step is open,
// quietly otherwise. A run that changed nothing says nothing.
func TestDiscussItem_OwnerHearsOfANewVersion(t *testing.T) {
	parallel(t)
	h, _ := proposeHarness(t)
	_ = proposeOne(t, h, "mark PR 12 ready for review") // step 1, open
	for _, f := range []string{"home.html", "notes.md"} {
		if err := os.WriteFile(filepath.Join(h.cfg.Workspace, f), []byte("v1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := h.DiscussItem("item:home.html", `{"kind":"wrote","step":"1"}`, true)
	if err != nil {
		t.Fatal(err)
	}
	sa := h.agentByID(r.Agent)
	testwait.Until(t, "its first run", 0, func() bool { return idleNow(sa) })
	before := len(notices(h))
	sa.tell("What is it?")
	testwait.Until(t, "a run that changed nothing", 0, func() bool { return idleNow(sa) })
	if n := notices(h); len(n) != before {
		t.Fatalf("an unchanged item was told: %q", n[before:])
	}
	if err := os.WriteFile(filepath.Join(h.cfg.Workspace, "home.html"), []byte("v2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sa.tell("Make the header blue")
	testwait.Until(t, "the owner told", 0, func() bool { return len(notices(h)) > before })
	n := notices(h)[before]
	for _, want := range []string{"home.html revised", "Changed by agent #", "Step 1 is open"} {
		if !strings.Contains(n, want) {
			t.Errorf("the notice has no %q: %q", want, n)
		}
	}

	// No step: an FYI, quiet.
	q, err := h.DiscussItem("item:notes.md", `{"kind":"wrote"}`, true)
	if err != nil {
		t.Fatal(err)
	}
	qa := h.agentByID(q.Agent)
	testwait.Until(t, "its first run", 0, func() bool { return idleNow(qa) })
	if err := os.WriteFile(filepath.Join(h.cfg.Workspace, "notes.md"), []byte("v2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	woke := len(notices(h))
	qa.tell("Shorter")
	testwait.Until(t, "the quiet note", 0, func() bool {
		for _, a := range asides(h) {
			if strings.Contains(a, "notes.md revised") {
				return true
			}
		}
		return false
	})
	if len(notices(h)) != woke {
		t.Fatalf("an FYI woke the owner: %q", notices(h)[woke:])
	}
}

// A step with deliverables or linked items is discussable (Carl
// 2026-12-21), with a step's brief; a plain open step is not.
func TestDiscuss_StepWithItems(t *testing.T) {
	parallel(t)
	h, _ := proposeHarness(t)
	if _, err := h.PlanImport("# Plan: ship\n\n## 1 [>] Write the notes\nfiles: notes.md\ndone when: notes.md is written\n\n## 2 [ ] Tidy up\ndone when: tidy\n", "", true); err != nil {
		t.Fatal(err)
	}
	r, err := h.Discuss("1", "", true)
	if err != nil || r.Agent == 0 {
		t.Fatalf("a step with files: %+v %v", r, err)
	}
	if p := h.agentByID(r.Agent).prompt; !strings.Contains(p, "what this step made") {
		t.Errorf("a step's brief:\n%s", p)
	}
	if _, err := h.Discuss("2", "", true); err == nil {
		t.Fatal("a plain step was discussed")
	}
}

// Carl 2026-12-21: "children can ask parents for more context". A
// discussion is told to read its parent's plan first, then to ask; its
// question reaches the parent addressed by its number, and the parent's
// answer is its next message.
func TestDiscussItem_AsksItsParent(t *testing.T) {
	parallel(t)
	h, _ := proposeHarness(t)
	r, err := h.DiscussItem("item:mockups/home.html", `{"kind":"wrote"}`, true)
	if err != nil {
		t.Fatal(err)
	}
	sa := h.agentByID(r.Agent)
	if !strings.Contains(sa.prompt, "read its plan ($DUN_PLAN)") || !strings.Contains(sa.prompt, "dunctl ask") {
		t.Errorf("the brief says nothing of asking its parent:\n%s", sa.prompt)
	}
	testwait.Until(t, "its first run", 0, func() bool { return idleNow(sa) })
	child := sa.harness()
	out, msg := ctlCall(t, child, child.control.token, "ask", map[string]any{"question": "Why blue for mockup 3?"})
	if msg != "" || !strings.Contains(out, "next message") {
		t.Fatalf("ask: %q %q", out, msg)
	}
	want := fmt.Sprintf("dunctl agent tell --child %d", sa.num)
	if n := notices(h); len(n) != 1 || !strings.Contains(n[0], "Why blue for mockup 3?") || !strings.Contains(n[0], want) || !strings.Contains(n[0], "item:mockups/home.html") {
		t.Fatalf("the parent's notice: %q", n)
	}
}
