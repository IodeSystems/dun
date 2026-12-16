package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/isoprofile"
)

// A session's profile is kept in its meta: a resumed engine without
// --profile runs at it; a sub-agent runs at it or stricter, never looser.
func TestBoxProfileKeptAndNarrowedOnly(t *testing.T) {
	root := t.TempDir()
	sec, _ := isoprofile.Lookup("secure")
	if got, err := BoxProfileFor(root, "s1", "secure"); err != nil || got != sec {
		t.Fatalf("--profile secure: %+v %v", got, err)
	}
	if got, err := BoxProfileFor(root, "s1", ""); err != nil || got != sec {
		t.Fatalf("resumed without the flag: %+v %v", got, err)
	}
	if got, _ := BoxProfileFor(root, "s2", ""); !isoprofile.IsNone(got) {
		t.Fatalf("a new session with no flag has none: %+v", got)
	}
	meta := LoadSessionMeta(root, "s1")
	meta.Box.Hash = "0000000000000000"
	if err := SaveSessionMeta(root, "s1", meta); err != nil {
		t.Fatal(err)
	}
	if _, err := BoxProfileFor(root, "s1", ""); err == nil {
		t.Fatal("a kept stamp this release does not resolve the same is refused")
	}

	if got, err := childBox(sec, ""); err != nil || got != sec {
		t.Fatal("a sub-agent inherits")
	}
	par, _ := isoprofile.Lookup("paranoid")
	if got, err := childBox(sec, "paranoid"); err != nil || got != par {
		t.Fatal("a sub-agent narrows")
	}
	if _, err := childBox(sec, "open"); err == nil || !strings.Contains(err.Error(), "only the person widens") {
		t.Fatalf("a sub-agent never widens: %v", err)
	}
	if got := isoprofile.Stricter(sec, isoprofile.None); got != sec {
		t.Fatal("childConfig keeps the parent's when the run names none")
	}
}
