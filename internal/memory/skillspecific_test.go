package memory

import (
	"os"
	"path/filepath"
	"testing"
)

// A skill draft is held to a lesson's content checks: a path, a file name,
// the task's marked words, the episode's identifiers and the workspace's
// file names are its task's; general prose is not.
func TestSkillSpecific(t *testing.T) {
	ws := t.TempDir()
	_ = os.MkdirAll(filepath.Join(ws, "widget_store"), 0o755)
	task := "Fix `parseWidget` so the importer works"
	episode := `{"command":"go test ./pkg -run TestImportRows"}`
	general := "bisect failing build\nFind the change that broke a build.\nRun the tests on the midpoint change."
	if err := SkillSpecific(general, task, episode, ws); err != nil {
		t.Errorf("general: %v", err)
	}
	for _, bad := range []string{
		"Open the file at pkg/widget/store.go first.",
		"Check config.yaml before running.",
		"Call parseWidget with the rows.",
		"Run TestImportRows alone.",
		"Look in widget_store for the cache.",
	} {
		if SkillSpecific(general+"\n"+bad, task, episode, ws) == nil {
			t.Errorf("not rejected: %q", bad)
		}
	}
	if o := TermOverlap("bisect failing build", "bisect a failing build quickly"); o < 0.99 {
		t.Errorf("overlap %v", o)
	}
}

// A generic command's argument (`./...`, `../..`, `./*`) is not a path of
// the repo's; a concrete path or file name in the same command still is.
func TestSkillSpecific_GenericCommandArgs(t *testing.T) {
	ws := t.TempDir()
	for _, ok := range []string{
		"Run `go test ./...` before and after the change.",
		"Run make test, then git bisect between the two commits.",
		"List what is there with ls ./* first.",
	} {
		if err := SkillSpecific(ok, "", "", ws); err != nil {
			t.Errorf("generic command rejected: %q: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"Run `go test ./internal/store/...` before and after.",
		"Run make -C ./tools test.",
		"Run `go test ./...` and check main.go.",
	} {
		if SkillSpecific(bad, "", "", ws) == nil {
			t.Errorf("concrete path accepted: %q", bad)
		}
	}
}
