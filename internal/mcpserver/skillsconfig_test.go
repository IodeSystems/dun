package mcpserver

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/project"
)

// skills.extract: $DUN_HOME/mcp.json is the global layer, a repo's dun.json
// wins over it, dun.local.json over both; a bad value is warned about and the
// layer below stands; no section anywhere is off.
func TestLoadSkills_Layers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DUN_HOME", home)
	dir := t.TempDir()
	if got, _ := LoadSkills(dir); got.Extract != "" {
		t.Fatalf("no section: %q, want unset", got.Extract)
	}
	writeJSON(t, home, "mcp.json", `{"skills":{"extract":"churn"}}`)
	if got, _ := LoadSkills(dir); got.Extract != SkillExtractChurn {
		t.Errorf("global: %q, want churn", got.Extract)
	}
	writeJSON(t, dir, project.ProjectServersFile, `{"skills":{"extract":"task"}}`)
	if got, _ := LoadSkills(dir); got.Extract != SkillExtractTask {
		t.Errorf("project over global: %q, want task", got.Extract)
	}
	writeJSON(t, dir, project.LocalServersFile, `{"skills":{"extract":"sometimes"}}`)
	got, warn := LoadSkills(dir)
	if got.Extract != SkillExtractTask || len(warn) != 1 || !strings.Contains(warn[0], "sometimes") {
		t.Errorf("bad local value: %q %v, want task and one warning", got.Extract, warn)
	}
}

func TestParseSkillExtract(t *testing.T) {
	for in, want := range map[string]string{"": "off", "off": "off", "0": "off", "Churn": "churn", " task ": "task"} {
		if got, err := ParseSkillExtract(in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	if _, err := ParseSkillExtract("always"); err == nil {
		t.Error("always: no error")
	}
}
