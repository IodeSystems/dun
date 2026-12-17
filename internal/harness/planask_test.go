package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// askLink is a PeerLink that keeps plan asks (cmd/dun's peerLink).
type askLink struct {
	fakePeers
	mu   sync.Mutex
	asks []proto.StepAsk
	err  error
}

func (l *askLink) AskPerson(_ context.Context, a proto.StepAsk) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return "", l.err
	}
	l.asks = append(l.asks, a)
	return "pa1", nil
}

func (l *askLink) got() []proto.StepAsk {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.asks)
}

const askPlan = `# Plan: launch the beta

## 1 [ ] Hero image
done when: ` + "`true`" + `

## 2 [ ] Announcement mail
done when: ` + "`true`" + `

## 3 [ ] Open sign-ups
needs: 1, 2
done when: ` + "`true`" + `
`

var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00")

func stepAskHarness(t *testing.T) (*Harness, string, *askLink) {
	t.Helper()
	link := &askLink{}
	h, ws := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	if _, err := h.PlanImport(askPlan, "", false); err != nil {
		t.Fatal(err)
	}
	return h, ws, link
}

// dunctl plan ask blocks the step on the person and returns at once; the
// kind follows from what is given, and the material is checked here.
func TestPlanAsk_BlocksAndInfersTheKind(t *testing.T) {
	h, ws, link := stepAskHarness(t)
	tok := h.control.token
	for _, f := range []string{"a.png", "b.png"} {
		if err := os.WriteFile(filepath.Join(ws, f), pngBytes, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, "mail.txt"), []byte("Hi,\n\nthe beta is open.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "notes.md"), []byte("# Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "c.png")
	if err := os.WriteFile(outside, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{"id": "1", "question": " "}, "a question"},
		{map[string]any{"id": "9", "question": "q?"}, "no step 9"},
		{map[string]any{"id": "1", "question": "Which?", "options": []string{"A"}, "recommend": "A"}, "at least two"},
		{map[string]any{"id": "1", "question": "Which?", "options": []string{"A", "B"}}, "--recommend"},
		{map[string]any{"id": "1", "question": "Pick", "picks": []string{"a.png"}}, "2 to 8 images"},
		{map[string]any{"id": "1", "question": "Pick", "picks": []string{"a.png", outside}}, "outside this session's folder"},
		{map[string]any{"id": "1", "question": "Pick", "picks": []string{"a.png", "mail.txt"}}, "not an image"},
		{map[string]any{"id": "2", "question": "OK?", "doc": "a.png"}, "not text"},
		{map[string]any{"id": "2", "question": "OK?", "kind": "approve"}, "--doc <file>"},
		{map[string]any{"id": "2", "question": "Words?", "kind": "text", "options": []string{"A", "B"}}, "--option is not for a clarify ask"},
	} {
		if _, msg := ctlCall(t, h, tok, "plan.ask", c.params); !strings.Contains(msg, c.want) {
			t.Errorf("%v: %q, want %q", c.params, msg, c.want)
		}
	}
	if n := len(link.got()); n != 0 {
		t.Fatalf("refused asks reached dund: %d", n)
	}
	if n := h.currentPlan().Get("1"); n.Status != taskgraph.Todo {
		t.Fatalf("a refused ask blocked the step: %s", n.Status)
	}

	out, msg := ctlCall(t, h, tok, "plan.ask", map[string]any{"id": "1", "question": "Landing hero: pick one", "picks": []string{"a.png,b.png"}})
	if msg != "" || !strings.Contains(out, "step 1 (choose: 2 images") || !strings.Contains(out, "do not wait") {
		t.Fatalf("choose: %q %q", out, msg)
	}
	n := h.currentPlan().Get("1")
	if n.Status != taskgraph.Blocked || n.Why != "Landing hero: pick one" || planfile.BlockedBy(n) != "you" || planfile.ReadyWhen(n) != planAskReadyWhen {
		t.Fatalf("step 1: %s %q %q %q", n.Status, n.Why, planfile.BlockedBy(n), planfile.ReadyWhen(n))
	}
	if _, msg := ctlCall(t, h, tok, "plan.ask", map[string]any{"id": "2", "question": "Send this?", "doc": "mail.txt"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.ask", map[string]any{"id": "3", "question": "Read these?", "doc": "notes.md"}); msg != "" {
		t.Fatal(msg)
	}
	asks := link.got()
	if len(asks) != 3 {
		t.Fatalf("asks: %+v", asks)
	}
	real, _ := filepath.EvalSymlinks(ws)
	if a := asks[0]; a.Kind != proto.AskChoose || a.Step != "1" || a.StepTitle != "Hero image" || a.Goal != "launch the beta" ||
		!slices.Equal(a.Picks, []string{filepath.Join(real, "a.png"), filepath.Join(real, "b.png")}) || !slices.Contains(a.Roots, real) {
		t.Fatalf("choose ask: %+v", a)
	}
	if a := asks[1]; a.Kind != proto.AskApprove || a.DocFormat != "text" || a.DocText != "Hi,\n\nthe beta is open.\n" {
		t.Fatalf("approve ask: %+v", a)
	}
	if a := asks[2]; a.DocFormat != "markdown" {
		t.Fatalf("a markdown doc: %+v", a)
	}

	// Closed, nothing waits on an answer.
	if _, msg := ctlCall(t, h, tok, "plan.drop", map[string]any{"id": "3", "reason": "later"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.ask", map[string]any{"id": "3", "question": "q?"}); !strings.Contains(msg, "is closed") {
		t.Fatalf("closed: %q", msg)
	}
}

// An answer ask carries its options, details and why; a text ask none. dund's
// refusal leaves the step as it was.
func TestPlanAsk_OptionsAndARefusal(t *testing.T) {
	h, _, link := stepAskHarness(t)
	tok := h.control.token
	if _, msg := ctlCall(t, h, tok, "plan.start", map[string]any{"id": "2"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.ask", map[string]any{"id": "1", "question": "Bless corrallm on hz?",
		"options": []string{"Yes, bless it", "No, confirm per pick"}, "details": []string{"runs without asking", "each pick asks"},
		"recommend": "Yes, bless it", "why": "  it runs unattended; I recommend blessing it "}); msg != "" {
		t.Fatal(msg)
	}
	a := link.got()[0]
	if a.Kind != proto.AskChoose || a.Recommend != "Yes, bless it" || a.Why != "it runs unattended; I recommend blessing it" ||
		!slices.Equal(a.Options, []proto.StepAskOption{{Label: "Yes, bless it", Detail: "runs without asking"}, {Label: "No, confirm per pick", Detail: "each pick asks"}}) {
		t.Fatalf("answer ask: %+v", a)
	}

	link.mu.Lock()
	link.err = errors.New("dund is gone")
	link.mu.Unlock()
	if _, msg := ctlCall(t, h, tok, "plan.ask", map[string]any{"id": "2", "question": "Words for the mail?"}); !strings.Contains(msg, "the step is as it was") {
		t.Fatalf("refused: %q", msg)
	}
	if n := h.currentPlan().Get("2"); n.Status != taskgraph.Doing || planfile.BlockedBy(n) != "" {
		t.Fatalf("step 2 after the refusal: %s %q", n.Status, planfile.BlockedBy(n))
	}
}

// The person's answer (dund's control plan-answer) is recorded in the
// step's body and unblocks it; a text that drops the answer gets it back.
func TestPlanAnswered_RecordsAndUnblocks(t *testing.T) {
	h, _, _ := stepAskHarness(t)
	tok := h.control.token
	if _, msg := ctlCall(t, h, tok, "plan.ask", map[string]any{"id": "1", "question": "Which hero?"}); msg != "" {
		t.Fatal(msg)
	}
	out := h.PlanAnswerCmd(`{"step":"1","line":"(asked \"Which hero?\"): you answered: the dark one."}`)
	if out != "plan-answer: step 1 answered and unblocked" {
		t.Fatalf("%q", out)
	}
	n := h.currentPlan().Get("1")
	want := planfile.AnswerPrefix + `(asked "Which hero?"): you answered: the dark one.`
	if n.Status != taskgraph.Todo || planfile.BlockedBy(n) != "" || planfile.ReadyWhen(n) != "" || !strings.Contains(n.Details, want) {
		t.Fatalf("step 1: %s %q %q", n.Status, planfile.BlockedBy(n), n.Details)
	}
	// Answered again (a resent control): recorded once.
	h.PlanAnswerCmd(`{"step":"1","line":"(asked \"Which hero?\"): you answered: the dark one."}`)
	if n := h.currentPlan().Get("1"); strings.Count(n.Details, want) != 1 {
		t.Fatalf("twice: %q", n.Details)
	}
	// The model's text without the paragraph: dun's, so it comes back.
	b, err := os.ReadFile(h.planPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := h.planWrite(strings.Replace(string(b), want, "", 1)); err != nil {
		t.Fatal(err)
	}
	if n := h.currentPlan().Get("1"); !strings.Contains(n.Details, want) {
		t.Fatalf("the answer was not kept: %q", n.Details)
	}
	if out := h.PlanAnswerCmd(`{"step":"9","line":"x"}`); !strings.Contains(out, "no step 9") {
		t.Fatalf("%q", out)
	}
}

// No dund, no plan ask: it says what to do instead.
func TestPlanAsk_NeedsDund(t *testing.T) {
	h, _ := harness(t)
	if _, err := h.PlanImport(askPlan, "", false); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, h.control.token, "plan.ask", map[string]any{"id": "1", "question": "q?"}); !strings.Contains(msg, "needs dund") {
		t.Fatalf("%q", msg)
	}
}

// An ask written in the plan file reaches dund as dunctl plan ask's does:
// an outbox item (its own ask) and a clarify ask, once each; a save that
// leaves them as they are asks nothing again.
func TestPlanFileAsk_OutboxAndClarifyReachDund(t *testing.T) {
	h, _, link := stepAskHarness(t)
	path := h.planPath()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(b), "## 2 [ ] Announcement mail\n", "## 2 [!] Announcement mail\n"+
		"reason: the reply goes out as you\nblocked by: you · outbox: text · to: #beta · in reply to: Dana in #beta: \"when does it open?\" · why: she asked\n", 1)
	text = strings.Replace(text, "## 1 [ ] Hero image\n", "## 1 [!] Hero image\n"+
		"reason: the brief is ambiguous\nblocked by: you · ask: Which hero? · kind: clarify · readings: dark: the night shot; light: the day shot · recommend: dark · decides: you: it is the look of the page\n", 1)
	text = strings.Replace(text, "## 3 [ ]", "Sign-ups open Friday.\n\n```text\nIt opens Friday.\n```\n\n## 3 [ ]", 1)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := h.planCheck(); out != "" && strings.Contains(out, "put back") {
		t.Fatalf("refused: %s", out)
	}
	asks := link.got()
	if len(asks) != 2 {
		t.Fatalf("asks: %+v", asks)
	}
	byStep := map[string]proto.StepAsk{asks[0].Step: asks[0], asks[1].Step: asks[1]}
	if a := byStep["2"]; a.Kind != proto.AskOutbox || a.Outbox == nil || a.Outbox.Text != "It opens Friday." || a.Outbox.To != "#beta" || a.Why != "she asked" {
		t.Fatalf("outbox ask: %+v %+v", a, a.Outbox)
	}
	if a := byStep["1"]; a.Kind != proto.AskClarify || len(a.Options) != 2 || a.Options[0].Detail != "the night shot" || a.Decides != "you" {
		t.Fatalf("clarify ask: %+v", a)
	}
	cur, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(cur), "Sign-ups open Friday.", "Sign-ups open Friday, at noon.", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	h.planCheck()
	if n := len(link.got()); n != 2 {
		t.Fatalf("the same asks were asked again: %d", n)
	}
}
