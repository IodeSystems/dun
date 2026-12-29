package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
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

func (l *askLink) Ask(_ context.Context, a proto.StepAsk) (proto.StepAsk, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return proto.StepAsk{}, l.err
	}
	l.asks = append(l.asks, a)
	a.ID = "pa1"
	return a, nil
}

func (l *askLink) AnswerAsk(context.Context, proto.PlanAnswer) (string, error) {
	return "", errors.New("no ask waits on this session")
}

func (l *askLink) AskRecord(context.Context) (proto.AskRecord, error) { return proto.AskRecord{}, nil }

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

// askOn writes an ask on step id in the plan file, as the model does:
// the step [!] blocked by you with ask: q and fields (more field lines,
// "" none), through the write tool's path. The write's refusal, else what
// its moves said.
func askOn(t *testing.T, h *Harness, id, q, fields string) (string, error) {
	t.Helper()
	b, err := os.ReadFile(h.planPath())
	if err != nil {
		t.Fatal(err)
	}
	head := regexp.MustCompile(`(?m)^## ` + regexp.QuoteMeta(id) + ` \[.\] (.*)\n`)
	m := head.FindStringSubmatch(string(b))
	if m == nil {
		t.Fatalf("no step %s in:\n%s", id, b)
	}
	lines := "## " + id + " [!] " + m[1] + "\nreason: " + q + "\nblocked by: you\nask: " + q + "\n"
	if fields != "" {
		lines += fields + "\n"
	}
	if err := h.planWrite(strings.Replace(string(b), m[0], lines, 1)); err != nil {
		return "", err
	}
	return h.takeMoveNote(), nil
}

// An ask written in the plan file blocks the step on the person and the
// write returns at once; the kind follows from the fields, and the
// material is checked before the save is kept: a bad one refuses it.
func TestPlanAsk_BlocksAndInfersTheKind(t *testing.T) {
	parallel(t)
	h, ws, link := stepAskHarness(t)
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
		id, q, fields string
		want          string
	}{
		{"1", "Which?", "options: A\nrecommend: A", "at least two"},
		{"1", "Which?", "options: A, B", "recommend:"},
		{"1", "Pick", "picks: a.png", "2 to 8 images"},
		{"1", "Pick", "picks: a.png, " + outside, "outside this session's folder"},
		{"1", "Pick", "picks: a.png, mail.txt", "not an image"},
		{"2", "OK?", "doc: a.png", "not text"},
	} {
		if _, err := askOn(t, h, c.id, c.q, c.fields); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %q: %v, want %q", c.id, c.fields, err, c.want)
		}
	}
	if n := len(link.got()); n != 0 {
		t.Fatalf("refused asks reached dund: %d", n)
	}
	if n := h.currentPlan().Get("1"); n.Status != taskgraph.Todo {
		t.Fatalf("a refused ask blocked the step: %s", n.Status)
	}

	if out, err := askOn(t, h, "1", "Landing hero: pick one", "picks: a.png, b.png"); err != nil || out != "" {
		t.Fatalf("choose: %q %v", out, err)
	}
	n := h.currentPlan().Get("1")
	if n.Status != taskgraph.Blocked || n.Why != "Landing hero: pick one" || planfile.BlockedBy(n) != "you" {
		t.Fatalf("step 1: %s %q %q", n.Status, n.Why, planfile.BlockedBy(n))
	}
	if _, err := askOn(t, h, "2", "Send this?", "doc: mail.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := askOn(t, h, "3", "Read these?", "doc: notes.md"); err != nil {
		t.Fatal(err)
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
}

// An answer ask carries its options and why. dund's refusal is said, and
// the step stays as written: the next save of it asks again.
func TestPlanAsk_OptionsAndARefusal(t *testing.T) {
	parallel(t)
	h, _, link := stepAskHarness(t)
	if _, err := askOn(t, h, "1", "Bless corrallm on hz?", "options: Yes bless it, No confirm per pick\nrecommend: Yes bless it\nwhy: it runs unattended; I recommend blessing it"); err != nil {
		t.Fatal(err)
	}
	a := link.got()[0]
	if a.Kind != proto.AskChoose || a.Recommend != "Yes bless it" || a.Why != "it runs unattended; I recommend blessing it" ||
		!slices.Equal(a.Options, []proto.StepAskOption{{Label: "Yes bless it"}, {Label: "No confirm per pick"}}) {
		t.Fatalf("answer ask: %+v", a)
	}

	link.mu.Lock()
	link.err = errors.New("dund is gone")
	link.mu.Unlock()
	if out, err := askOn(t, h, "2", "Words for the mail?", ""); err != nil || !strings.Contains(out, "was not kept (dund: dund is gone)") {
		t.Fatalf("refused: %q %v", out, err)
	}
}

// The person's answer (dund's control plan-answer) is recorded in the
// step's body and unblocks it; a text that drops the answer gets it back.
func TestPlanAnswered_RecordsAndUnblocks(t *testing.T) {
	parallel(t)
	h, _, _ := stepAskHarness(t)
	if _, err := askOn(t, h, "1", "Which hero?", ""); err != nil {
		t.Fatal(err)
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

// No dund: the ask is kept in the file, and the write says nothing keeps it.
func TestPlanAsk_NeedsDund(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	if _, err := h.PlanImport(askPlan, "", false); err != nil {
		t.Fatal(err)
	}
	if out, err := askOn(t, h, "1", "q?", ""); err != nil || !strings.Contains(out, "this session runs without dund") {
		t.Fatalf("%q %v", out, err)
	}
}

// A clarify ask written in the plan file reaches dund once; a save that
// leaves it as it is asks nothing again. A proposal written in the file is
// refused: it is made with propose.
func TestPlanFileAsk_ClarifyReachesDund(t *testing.T) {
	parallel(t)
	h, _, link := stepAskHarness(t)
	path := h.planPath()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(b), "## 1 [ ] Hero image\n", "## 1 [!] Hero image\n"+
		"reason: the brief is ambiguous\nblocked by: you · ask: Which hero? · kind: clarify · readings: dark: the night shot; light: the day shot · recommend: dark · decides: you: it is the look of the page\n", 1)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := h.planCheck(); out != "" && strings.Contains(out, "put back") {
		t.Fatalf("refused: %s", out)
	}
	asks := link.got()
	if len(asks) != 1 || asks[0].Kind != proto.AskClarify || len(asks[0].Options) != 2 || asks[0].Options[0].Detail != "the night shot" || asks[0].Decides != "you" {
		t.Fatalf("clarify ask: %+v", asks)
	}
	h.planCheck()
	if n := len(link.got()); n != 1 {
		t.Fatalf("the same ask was asked again: %d", n)
	}
	cur, _ := os.ReadFile(path)
	forged := strings.Replace(string(cur), "## 2 [ ] Announcement mail\n", "## 2 [!] Announcement mail\nreason: r\n"+
		"blocked by: you · propose: text · use: reply in #beta · why: she asked\n\n```text\nIt opens Friday.\n```\n", 1)
	if err := h.planWrite(forged); err == nil || !strings.Contains(err.Error(), "propose tool") {
		t.Fatalf("a proposal written in the file: %v", err)
	}
}

// An imported plan's ask (a step blocked by you with an ask: line) reaches
// dund at the import, as a save of the file does: else the step reads
// "waiting on you" and no one is asked.
func TestPlanImport_AskReachesDund(t *testing.T) {
	parallel(t)
	h, _, link := stepAskHarness(t)
	plan := "# Plan: Friday's release\n\n## 1 [ ] Check the README\ndone when: the README says how to run greet\n\n" +
		"## 2 [!] Pick the version number\nreason: the person decides\nblocked by: you\nask: Which version should Friday's release be?\n" +
		"options: v1.1.0, v2.0.0\nrecommend: v1.1.0\nwhy: nothing breaks for the team\ndone when: the person answered\n"
	out, err := h.PlanImport(plan, "", true)
	if err != nil || strings.Contains(out, "not kept") {
		t.Fatalf("import: %q %v", out, err)
	}
	asks := link.got()
	if len(asks) != 1 || asks[0].Step != "2" || asks[0].Question != "Which version should Friday's release be?" || len(asks[0].Options) != 2 {
		t.Fatalf("asks: %+v", asks)
	}
}
