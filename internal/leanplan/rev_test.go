package leanplan

import (
	"strings"
	"testing"
)

func TestStampAndRevLine(t *testing.T) {
	stored, _ := Parse(Header + "# Plan: g\n\n## 1 [ ] a\ndone when: x\n\n## 2 [ ] b\ndone when: y\n")
	Stamp(nil, stored)
	if Rev(stored) != 1 || StepRev(stored.Get("2")) != 1 {
		t.Fatalf("first stamp: %d", Rev(stored))
	}
	next := stored.Clone()
	next.Get("2").DoneWhen = "z"
	Stamp(stored, &next)
	if StepRev(next.Get("1")) != 1 || StepRev(next.Get("2")) != 2 || Rev(&next) != 2 {
		t.Errorf("revs: %d %d", StepRev(next.Get("1")), StepRev(next.Get("2")))
	}
	md := Markdown(&next)
	if !strings.HasPrefix(md, Header+RevLine(2)+"\n") {
		t.Errorf("no rev line after the header:\n%s", md)
	}
	if r, ok := TextRev(md); !ok || r != 2 {
		t.Errorf("TextRev %d %v", r, ok)
	}
	if g, probs := Parse(md); len(probs) > 0 || g.Get("2").DoneWhen != "z" {
		t.Errorf("the rev line is not ignored: %v", probs)
	}
	if s := SetRev(md, 5); !strings.Contains(s, RevLine(5)) || strings.Contains(s, RevLine(2)) {
		t.Errorf("SetRev replace:\n%s", s)
	}
	if s := SetRev("# Plan: g\n", 3); !strings.HasPrefix(s, RevLine(3)+"\n# Plan: g") {
		t.Errorf("SetRev insert: %q", s)
	}
	if _, ok := TextRev("# Plan: g\n\n## 1 [ ] a\n" + RevLine(4) + "\n"); ok {
		t.Error("a rev line inside a step counts")
	}
}

func TestStale(t *testing.T) {
	stored, _ := Parse(Header + "# Plan: g\n\n## 1 [ ] a\ndone when: x\n\n## 2 [ ] b\ndone when: y\n")
	Stamp(nil, stored)
	old := Markdown(stored) // rev 1
	now := stored.Clone()
	now.Get("2").DoneWhen = "y2"
	Stamp(stored, &now) // step 2 at rev 2

	// the old text with step 1 edited: it would put step 2 back.
	text := strings.Replace(old, "## 1 [ ] a", "## 1 [ ] a b", 1)
	g, _ := Parse(text)
	msg := Stale(&now, Merge(&now, g), text)
	for _, want := range []string{"rev 1", "rev 2 now", "step 2 (rev 2)", "- done when: y", "+ done when: y2"} {
		if !strings.Contains(msg, want) {
			t.Errorf("no %q in %q", want, msg)
		}
	}
	if strings.Contains(msg, "step 1") {
		t.Errorf("an unchanged step is in the diff: %q", msg)
	}
	// the same text, current: fine; no rev line: fine; step 2 as it is now: fine.
	if s := Stale(&now, Merge(&now, g), SetRev(text, 2)); s != "" {
		t.Errorf("current: %q", s)
	}
	if s := Stale(&now, Merge(&now, g), SetRev(text, 0)); s != "" {
		t.Errorf("no rev line: %q", s)
	}
	text3 := strings.Replace(text, "done when: y\n", "done when: y2\n", 1)
	g3, _ := Parse(text3)
	if s := Stale(&now, Merge(&now, g3), text3); s != "" {
		t.Errorf("holds the change: %q", s)
	}
}

func TestLineDiff(t *testing.T) {
	got := strings.Join(LineDiff("a\nb\nc\n", "a\nB\nc\nd\n"), "|")
	if got != "- b|+ B|+ d" {
		t.Errorf("%q", got)
	}
}

func TestKeepDunFields(t *testing.T) {
	note := NotePrefix + "1 (child 1): differs:\n- x"
	stored, _ := Parse(Header + "# Plan: g\n\n## 1 [x] a\ndone when: x\naccount: did\n\n## 2 [>] b\nowner: child 3\ndone when: y\nresult: /r.md\n\nbody\n\n" + note + "\n")
	text := Header + "# Plan: g\n\n## 1 [x] a\ndone when: x\n\n## 2 [>] b\ndone when: y\n\nbody, more\n"
	g, err := Check(stored, text)
	if err != nil {
		t.Fatal(err)
	}
	if n := g.Get("1"); n.Account != "did" {
		t.Errorf("account %q", n.Account)
	}
	n := g.Get("2")
	if n.Owner != "child 3" || n.Result != "/r.md" || !strings.Contains(n.Details, note) || !strings.HasPrefix(n.Details, "body, more") {
		t.Errorf("step 2: %+v", n)
	}
	if !Kept(stored, text) || Kept(stored, Markdown(stored)) {
		t.Error("Kept")
	}
}
