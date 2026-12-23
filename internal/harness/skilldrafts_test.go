package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Approve moves a draft into the project's .dun/skills, where it loads;
// --global into $DUN_HOME/skills; reject moves it aside, and the same draft
// is then a duplicate. Each review is counted by who made it.
func TestSkillDrafts_Review(t *testing.T) {
	parallel(t)
	second := strings.Replace(goodDraft, "Bisect Failing Build", "halve the change range", 1)
	second = strings.Replace(second, "Find which change broke a build by halving the range of changes.", "Narrow a regression down to one commit with a midpoint search.", 1)
	h, _ := skillHarness(t, "churn", goodDraft, second, goodDraft)
	ep := skillEpisode{Trigger: "churn", Fails: 3, Fix: skillCall{Tool: "exec"}}
	h.skillHold(ep)
	h.skillHold(ep)
	h.skillFlush(context.Background())
	out, err := h.SkillDraftsCommand("drafts")
	if err != nil || !strings.Contains(out, "bisect-failing-build") || !strings.Contains(out, "halve-the-change-range") {
		t.Fatalf("drafts: %q %v", out, err)
	}
	if out, err = h.SkillDraftsCommand("show bisect-failing-build"); err != nil || !strings.Contains(out, "## Steps") {
		t.Fatalf("show: %q %v", out, err)
	}
	if out, err = h.SkillDraftsCommand("approve bisect-failing-build"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	want := filepath.Join(h.cfg.Workspace, ".dun", "skills", "bisect-failing-build", "SKILL.md")
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("approved draft not at %s: %v (%s)", want, err, out)
	}
	found := false
	for _, s := range h.Skills() {
		found = found || s.Name == "bisect-failing-build"
	}
	if !found {
		t.Error("an approved draft is not loaded")
	}
	if _, err := h.SkillDraftsCommand("approve bisect-failing-build"); err == nil {
		t.Error("approved twice")
	}
	if out, err = h.SkillDraftsCommand("reject halve-the-change-range"); err != nil {
		t.Fatalf("reject: %q %v", out, err)
	}
	if out, _ = h.SkillDraftsCommand(""); !strings.Contains(out, "none") {
		t.Errorf("after review: %q", out)
	}
	// Drafted again: like the skill now loaded.
	h.skillHold(ep)
	outs := h.skillFlush(context.Background())
	if len(outs) != 1 || !strings.HasPrefix(outs[0], "duplicate") {
		t.Errorf("again: %v", outs)
	}
	st := h.SkillStats()
	if st.Approved != 1 || st.Declined != 1 || st.Duplicate != 1 {
		t.Errorf("stats %+v", *st)
	}
}

// dunctl skill drafts lists the drafts for the model; it cannot approve
// or reject them (no such verbs): that is the person's /skill. A sub-agent
// cannot list them.
func TestSkillDrafts_DunctlListsOnly(t *testing.T) {
	h, _ := skillHarness(t, "churn", goodDraft)
	h.skillHold(skillEpisode{Trigger: "churn", Fails: 3, Fix: skillCall{Tool: "exec"}})
	h.skillFlush(context.Background())
	tok := h.control.token
	if out, msg := ctlCall(t, h, tok, "skill.drafts", nil); msg != "" || !strings.Contains(out, "bisect-failing-build") {
		t.Fatalf("drafts: %q %q", out, msg)
	}
	for _, m := range []string{"skill.approve", "skill.reject"} {
		if _, msg := ctlCall(t, h, tok, m, map[string]any{"name": "bisect-failing-build"}); msg == "" {
			t.Errorf("%s answered: the model approved or rejected a draft", m)
		}
	}
	if d := h.skillDrafts(false); len(d) != 1 {
		t.Errorf("drafts after the model's tries: %+v", d)
	}
	if out, err := h.SkillDraftsCommand("approve bisect-failing-build --global"); err != nil {
		t.Fatalf("person's approve --global: %q %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(DunHome(), "skills", "bisect-failing-build", "SKILL.md")); err != nil {
		t.Errorf("global approve: %v", err)
	}
	child := &Harness{parent: h}
	if _, err := child.skillDraftsDo(nil); err == nil {
		t.Error("a sub-agent listed the drafts")
	}
}
