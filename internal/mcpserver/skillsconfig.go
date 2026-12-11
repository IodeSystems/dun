package mcpserver

import (
	"fmt"
	"strings"
)

// SkillsConfig is the "skills" section of dun.json: skill extraction
// (harness/skillextract.go, docs/sessions.md "Skill extraction"). Read across the same layers as
// LoadRag ($DUN_HOME/mcp.json < dun.json < dun.local.json); a later layer's
// value wins.
type SkillsConfig struct {
	// Extract is when dun drafts a skill from the session: off (the
	// default), churn (a run of failed tool calls ended by a call that
	// worked) or task (a plan step closed done). DUN_SKILL_EXTRACT wins.
	Extract string `json:"extract,omitempty"`
}

// The values of SkillsConfig.Extract.
const (
	SkillExtractOff   = "off"
	SkillExtractChurn = "churn"
	SkillExtractTask  = "task"
)

// ParseSkillExtract checks an extract value; "" is off.
func ParseSkillExtract(s string) (string, error) {
	switch v := strings.ToLower(strings.TrimSpace(s)); v {
	case "", SkillExtractOff, "0", "false", "no":
		return SkillExtractOff, nil
	case SkillExtractChurn, SkillExtractTask:
		return v, nil
	}
	return SkillExtractOff, fmt.Errorf("skills.extract %q: off, churn or task", s)
}

// LoadSkills is the effective skills section for dir. A value that does not
// parse is reported and ignored (the layer below stands).
func LoadSkills(dir string) (SkillsConfig, []string) {
	var out SkillsConfig
	var warn []string
	for _, p := range append([]string{UserServersFile()}, serverConfigPaths(dir)...) {
		f, err := ReadConfig(p)
		if err != nil || f == nil || f.Skills == nil {
			continue
		}
		if s := strings.TrimSpace(f.Skills.Extract); s != "" {
			v, err := ParseSkillExtract(s)
			if err != nil {
				warn = append(warn, p+": "+err.Error()+"; ignored")
				continue
			}
			out.Extract = v
		}
	}
	return out, warn
}
