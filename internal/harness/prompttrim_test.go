package harness

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestExecToolDef_PersonNote(t *testing.T) {
	parallel(t)
	if d := execToolDef(true, nil).Function.Description; !strings.Contains(d, "If the user writes while you wait") {
		t.Errorf("with a person: %s", d)
	}
	d := execToolDef(false, nil).Function.Description
	if strings.Contains(d, "user") || !strings.Contains(d, "do not sleep or poll") || !strings.Contains(d, "sub-agent finishes while you wait") {
		t.Errorf("without a person: %s", d)
	}
}

func TestSkillDesc_CutsByRuneAtAWord(t *testing.T) {
	parallel(t)
	if d := "short one"; skillDesc(d) != d {
		t.Error("a short description changed")
	}
	long := strings.Repeat("héllo wörld ", 30)
	got := skillDesc(long)
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "…") || utf8.RuneCountInString(got) > skillDescMax {
		t.Errorf("cut: %q (%d runes)", got, utf8.RuneCountInString(got))
	}
	if body := strings.TrimSuffix(got, "…"); !strings.HasSuffix(body, "wörld") && !strings.HasSuffix(body, "héllo") {
		t.Errorf("not cut at a word: %q", got)
	}
	if got := skillDesc(strings.Repeat("é", 300)); utf8.RuneCountInString(got) != skillDescMax {
		t.Errorf("no space to cut at: %d runes", utf8.RuneCountInString(got))
	}
}
