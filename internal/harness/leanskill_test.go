package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLeanSkill_LsShowOffUnknown(t *testing.T) {
	h, _ := leanHarness(t)
	home := t.TempDir()
	defer func(f func() (string, error)) { userHomeDir = f }(userHomeDir)
	userHomeDir = func() (string, error) { return home, nil }
	root := filepath.Join(home, ".claude", "skills")
	writeSkill(t, root, "deploy", "---\nname: deploy\ndescription: ship it\n---\nstep one\nstep two")
	os.WriteFile(filepath.Join(root, "deploy", "ref.md"), []byte("ref"), 0o644)
	tok := h.lean.token

	out, msg := ctlCall(t, h, tok, "skill.ls", nil)
	if msg != "" || !strings.Contains(out, "deploy: ship it") {
		t.Fatalf("ls: %q %q", out, msg)
	}
	out, msg = ctlCall(t, h, tok, "skill.show", map[string]any{"name": "deploy"})
	if msg != "" || !strings.Contains(out, "step one") || !strings.Contains(out, filepath.Join(root, "deploy", "ref.md")) || strings.Contains(out, "description:") {
		t.Fatalf("show: %q %q", out, msg)
	}
	if _, msg = ctlCall(t, h, tok, "skill.show", map[string]any{"name": "nope"}); !strings.Contains(msg, `no skill "nope"`) || !strings.Contains(msg, "deploy") {
		t.Errorf("unknown: %q", msg)
	}
	off := false
	if _, err := h.SetSwitch("skills", "deploy", "session", &off); err != nil {
		t.Fatal(err)
	}
	out, _ = ctlCall(t, h, tok, "skill.ls", nil)
	if strings.Contains(out, "deploy") {
		t.Errorf("off skill listed: %q", out)
	}
	if _, msg = ctlCall(t, h, tok, "skill.show", map[string]any{"name": "deploy"}); !strings.Contains(msg, "switched off") {
		t.Errorf("show off: %q", msg)
	}
}
