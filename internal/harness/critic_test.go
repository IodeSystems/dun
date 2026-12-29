package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// The author's account, which a critic never gets.
const authorAccount = "AUTHOR-ACCOUNT: all done, every case handled"

// criticHarness is a session whose step 1 (review: critic) has a child
// from dund, and its workspace holds the child's change.
func criticHarness(t *testing.T, conduct bool) (*Harness, string, *stepLink) {
	t.Helper()
	h, ws, link := stepHarness(t, func(c *Config) { c.NoPlanAdvance = true; c.Conduct = conduct })
	plan := "# Plan: x\n\n## 1 [ ] Parse the flag\nagent: sub\nfiles: a.txt\nreview: critic\ndone when: `test -f a.txt`\n"
	if _, err := h.PlanImport(plan, "", false); err != nil {
		t.Fatal(err)
	}
	if !conduct {
		if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
			t.Fatal(msg)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("CHANGED-LINE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return h, ws, link
}

// reportForReview is the step child's report; it returns the critic's
// spawn request once the report is held for it.
func reportForReview(t *testing.T, h *Harness, ws string, link *stepLink, critics int) PlanSpawnRequest {
	t.Helper()
	reportStep(t, h, "1", authorAccount, &proto.StepRun{Rounds: 1, Written: []string{filepath.Join(ws, "a.txt")}})
	var sp []PlanSpawnRequest
	waitUntil(t, "the critic's spawn", func() bool { sp = link.got(); return len(sp) == 1+critics })
	return sp[len(sp)-1]
}

// criticSays is critic id's settle message, as dund sends it.
func criticSays(t *testing.T, h *Harness, id, reply string) {
	t.Helper()
	h.PeerMessageAs(id, "site:"+id, "site:"+id+" finished: "+reply, true, false, "")
	waitUntil(t, "the verdict acted on", func() bool {
		h.control.mu.Lock()
		defer h.control.mu.Unlock()
		return h.control.joining == 0
	})
}

func criticLine(h *Harness) string { return planfile.Critic(h.currentPlan().Get("1")) }

// A step with review: critic spawns a critic after its child's report:
// a session by the one spawn request (no step), counted as a child, whose
// brief has the step, the change and the checklist, never the author's
// report. The report waits for its verdict.
func TestCritic_SpawnedAfterTheReportWithoutTheAuthorsReport(t *testing.T) {
	parallel(t)
	h, ws, link := criticHarness(t, false)
	req := reportForReview(t, h, ws, link, 1)
	if req.Step != "" || req.Folder != h.Workspace() {
		t.Fatalf("the critic's spawn: %+v", req)
	}
	for _, want := range []string{"Step 1: Parse the flag", "Done when: `test -f a.txt`", "CHANGED-LINE", "Can it hang or deadlock", "VERDICT: pass"} {
		if !strings.Contains(req.Brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, req.Brief)
		}
	}
	if strings.Contains(req.Brief, "AUTHOR-ACCOUNT") {
		t.Fatalf("the brief carries the author's report:\n%s", req.Brief)
	}
	if n := h.kidsRunning(); n != 1 {
		t.Errorf("running children: %d, want the critic", n)
	}
	if note := h.liftQueued("", ""); strings.Contains(note, "AUTHOR-ACCOUNT") {
		t.Errorf("the report reached the parent before the verdict: %q", note)
	}
	if got := criticLine(h); got != "reviewing (round 1)" {
		t.Errorf("critic: %q", got)
	}
}

// pass: the held report reaches the parent with the verdict, and the
// step's row line says pass.
func TestCritic_PassClosesTheReview(t *testing.T) {
	parallel(t)
	h, ws, link := criticHarness(t, true)
	reportForReview(t, h, ws, link, 1)
	criticSays(t, h, "kid2", "Read a.txt; it matches done when.\nVERDICT: pass")
	note := h.liftQueued("", "")
	if !strings.Contains(note, "AUTHOR-ACCOUNT") || !strings.Contains(note, "critic: pass (round 1") || !strings.Contains(note, "It conforms") {
		t.Fatalf("the parent's notice: %q", note)
	}
	if got := criticLine(h); got != "pass (round 1)" {
		t.Errorf("critic: %q", got)
	}
	if n := h.kidsRunning(); n != 0 {
		t.Errorf("running: %d", n)
	}
	if len(link.sentTo("kid1")) != 0 {
		t.Errorf("the child was sent back on a pass: %q", link.sentTo("kid1"))
	}
}

// findings: the child gets them as its next brief and works again; its
// next report is reviewed again; the parent hears nothing meanwhile.
func TestCritic_FindingsReopenWithTheFindings(t *testing.T) {
	parallel(t)
	h, ws, link := criticHarness(t, false)
	reportForReview(t, h, ws, link, 1)
	criticSays(t, h, "kid2", "VERDICT: findings\n- a.txt:1 | an empty flag value | parse it as unset")
	back := link.sentTo("kid1")
	if len(back) != 1 || !strings.Contains(back[0], "a.txt:1 | an empty flag value | parse it as unset") {
		t.Fatalf("the child's next brief: %q", back)
	}
	if k := h.kidOn("1"); k == nil || !k.running {
		t.Fatalf("the child is not working again: %+v", k)
	}
	if got := criticLine(h); got != "1 finding, sent back (round 1)" {
		t.Errorf("critic: %q", got)
	}
	if note := h.liftQueued("", ""); strings.Contains(note, "AUTHOR-ACCOUNT") {
		t.Errorf("the parent heard the report: %q", note)
	}
	req := reportForReview(t, h, ws, link, 2)
	if !strings.Contains(req.Brief, "Step 1: Parse the flag") {
		t.Fatalf("round 2's brief: %s", req.Brief)
	}
	criticSays(t, h, "kid3", "VERDICT: pass")
	if got := criticLine(h); got != "pass (round 2)" {
		t.Errorf("critic: %q", got)
	}
}

// After two reopens the third findings go to the parent with the report
// and the findings: the parent decides.
func TestCritic_AThirdRoundAsksTheParent(t *testing.T) {
	parallel(t)
	h, ws, link := criticHarness(t, false)
	for round := 1; round <= 3; round++ {
		reportForReview(t, h, ws, link, round)
		criticSays(t, h, "kid"+string(rune('1'+round)), "VERDICT: findings\n- a.txt:1 | x | y")
	}
	if back := link.sentTo("kid1"); len(back) != criticReopens {
		t.Fatalf("sent back %d times, want %d: %q", len(back), criticReopens, back)
	}
	note := h.liftQueued("", "")
	if !strings.Contains(note, "AUTHOR-ACCOUNT") || !strings.Contains(note, "critic: findings in 3 rounds") || !strings.Contains(note, "a.txt:1 | x | y") ||
		!strings.Contains(note, "Decide: close the step") {
		t.Fatalf("the parent's notice: %q", note)
	}
	if got := criticLine(h); got != "1 finding after 3 rounds: yours to decide" {
		t.Errorf("critic: %q", got)
	}
	if k := h.kidOn("1"); k == nil || k.running {
		t.Errorf("the child: %+v", k)
	}
}

// A reply with no verdict goes to the parent with the critic's words.
func TestCritic_NoVerdictGoesToTheParent(t *testing.T) {
	parallel(t)
	h, ws, link := criticHarness(t, false)
	reportForReview(t, h, ws, link, 1)
	criticSays(t, h, "kid2", "I could not read the tree.")
	if note := h.liftQueued("", ""); !strings.Contains(note, "gave no verdict") || !strings.Contains(note, "I could not read the tree.") {
		t.Fatalf("the parent's notice: %q", note)
	}
}

func TestCriticVerdict(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		in       string
		pass, ok bool
		n        int
	}{
		{"fine\nVERDICT: pass", true, true, 0},
		{"VERDICT: findings\n- a | b | c\n- d | e | f", false, true, 2},
		{"VERDICT: findings", false, false, 0},
		{"looks ok", false, false, 0},
	} {
		pass, fs, ok := criticVerdict(c.in)
		if pass != c.pass || ok != c.ok || len(fs) != c.n {
			t.Errorf("%q: %v %v %v", c.in, pass, fs, ok)
		}
	}
}

// review: takes one value.
func TestCritic_ReviewFieldIsChecked(t *testing.T) {
	parallel(t)
	_, _, probs := planfile.ParsePreamble("# Plan: x\n\n## 1 [ ] a\nreview: someone\ndone when: x\n")
	if len(probs) != 1 || !strings.Contains(probs[0].Msg, `the only value is "review: critic"`) {
		t.Fatalf("problems: %+v", probs)
	}
}
