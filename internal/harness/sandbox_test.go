package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/sandbox"
)

// A session's profile is kept in its meta: a resumed engine without
// --sandbox runs at it; a sub-agent runs at it or stricter, never looser.
func TestBoxProfileKeptAndNarrowedOnly(t *testing.T) {
	parallel(t)
	root := t.TempDir()
	sec, _ := sandbox.Lookup("secure")
	if got, err := SandboxFor(root, "s1", "secure"); err != nil || got != sec {
		t.Fatalf("--sandbox secure: %+v %v", got, err)
	}
	if got, err := SandboxFor(root, "s1", ""); err != nil || got != sec {
		t.Fatalf("resumed without the flag: %+v %v", got, err)
	}
	if got, _ := SandboxFor(root, "s2", ""); !sandbox.IsNone(got) {
		t.Fatalf("a new session with no flag has none: %+v", got)
	}
	meta := LoadSessionMeta(root, "s1")
	meta.Box.Hash = "0000000000000000"
	if err := SaveSessionMeta(root, "s1", meta); err != nil {
		t.Fatal(err)
	}
	if _, err := SandboxFor(root, "s1", ""); err == nil {
		t.Fatal("a kept stamp this release does not resolve the same is refused")
	}

	if got, err := childBox(sec, ""); err != nil || got != sec {
		t.Fatal("a sub-agent inherits")
	}
	par, _ := sandbox.Lookup("paranoid")
	if got, err := childBox(sec, "paranoid"); err != nil || got != par {
		t.Fatal("a sub-agent narrows")
	}
	if _, err := childBox(sec, "open"); err == nil || !strings.Contains(err.Error(), "only the person widens") {
		t.Fatalf("a sub-agent never widens: %v", err)
	}
	if got := sandbox.Stricter(sec, sandbox.None); got != sec {
		t.Fatal("childConfig keeps the parent's when the run names none")
	}
}
