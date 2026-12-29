package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
)

// A question's discussion (Carl 2026-12-28: "subagent for the ask is not
// clear that they should be able to answer the question, modify the
// question, and notify their parent"; docs/asks.md "One discussion per
// item").

// questionOne makes the main agent's question "Which db?" (SQLite,
// Postgres) its plan's step 1, kept by link's asks.
func questionOne(t *testing.T, h *Harness, link PlanAskLink) {
	t.Helper()
	if _, err := h.askNode(context.Background(), link, "Which db?", askParams{Options: []string{"SQLite", "Postgres"}, Recommended: []string{"SQLite"}}); err != nil {
		t.Fatal(err)
	}
	if n := h.currentPlan().Get("1"); n == nil || !plansvc.PendingQuestion(n) {
		t.Fatalf("no question on step 1: %s", planfile.Show(h.currentPlan()))
	}
}

// The question's brief names the three acts first, each with its command:
// record the person's answer, change the question in place, tell the
// parent. It never answers on its own judgment.
func TestDiscussBrief_AQuestionAnswersRevisesTellsItsParent(t *testing.T) {
	parallel(t)
	h, link := proposeHarness(t)
	questionOne(t, h, link)
	b := discussBrief(h.currentPlan(), h.currentPlan().Get("1"), "", "S")
	do := b[strings.Index(b, "What you do:"):]
	research := strings.Index(do, "Answer the person's questions about this item alone")
	for _, c := range []string{`dunctl interpret --as answered --words "<their words>"`, `dunctl revise 1 --question "<new question>"`, `dunctl msg S "<note>"`} {
		if i := strings.Index(do, c); i < 0 || i > research {
			t.Fatalf("%q is not among the first lines of What you do:\n%s", c, b)
		}
	}
	for _, w := range []string{"never record your draft without their yes in words", "Never ask it again as a new item", "Never approve, reject or answer it on your own judgment"} {
		if !strings.Contains(b, w) {
			t.Fatalf("no %q:\n%s", w, b)
		}
	}
	if strings.Contains(b, "say what you would ask instead") {
		t.Fatalf("the old line:\n%s", b)
	}
}
