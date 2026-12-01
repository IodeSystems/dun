package harness

import (
	"os"
	"path/filepath"
	"sort"

	"github.com/iodesystems/dun/internal/frontmatter"
)

// skilldrafts.go — the drafts skill extraction writes (skillextract.go),
// and the user's review of them: /skill drafts|approve|reject and dunctl
// skill drafts|approve|reject (root only). A draft lives in
// skillDraftsDir()/<name>/SKILL.md and is not loaded (no skill root holds
// it). Approve moves it into a skill root: the project's .dun/skills (the
// user's command creates the directory), or with --global $DUN_HOME/skills;
// skills.go loads it from the next request on. Reject moves it under
// .rejected/, where the duplicate check still finds it: a rejected draft is
// not drafted again.

// skillRejectedDir is the drafts directory's subdirectory of rejected ones.
const skillRejectedDir = ".rejected"

// SkillDraft is one draft, as /skill drafts lists it.
type SkillDraft struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Extracted   string `json:"extracted,omitempty"` // trigger and date
	Dir         string `json:"dir"`
	Rejected    bool   `json:"rejected,omitempty"`
}

// skillDrafts lists the drafts, by name; with rejected, the rejected ones
// after them.
func (h *Harness) skillDrafts(rejected bool) []SkillDraft {
	root := h.skillDraftsDir()
	out := readSkillDrafts(root, false)
	if rejected {
		out = append(out, readSkillDrafts(filepath.Join(root, skillRejectedDir), true)...)
	}
	return out
}

func readSkillDrafts(dir string, rejected bool) []SkillDraft {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []SkillDraft
	for _, e := range entries {
		if !e.IsDir() || e.Name() == skillRejectedDir {
			continue
		}
		d := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(filepath.Join(d, "SKILL.md"))
		if err != nil {
			continue
		}
		meta, _ := frontmatter.Split(string(b))
		out = append(out, SkillDraft{Name: firstNonEmptyStr(meta["name"], e.Name()), Description: meta["description"],
			Extracted: meta["extracted"], Dir: d, Rejected: rejected})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
