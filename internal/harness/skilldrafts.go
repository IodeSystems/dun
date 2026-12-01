package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/iodesystems/dun/internal/frontmatter"
	"github.com/iodesystems/dun/internal/project"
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

// Who reviewed a draft: the person (/skill), or the root agent (dunctl).
const (
	skillByUser  = "user"
	skillByAgent = "agent"
)

// SkillDraftsCommand is /skill drafts|show|approve|reject (the engine's
// control "skilldrafts"): action is the words after /skill.
func (h *Harness) SkillDraftsCommand(action string) (string, error) {
	return h.skillDraftsDo(strings.Fields(action), skillByUser)
}

// skillDraftsDo runs one review verb for by.
func (h *Harness) skillDraftsDo(args []string, by string) (string, error) {
	if h.parent != nil {
		return "", errors.New("skill drafts are the main session's: a sub-agent cannot review them")
	}
	verb := "drafts"
	if len(args) > 0 {
		verb, args = args[0], args[1:]
	}
	global := slices.Contains(args, "--global")
	args = slices.DeleteFunc(args, func(a string) bool { return a == "--global" })
	name := ""
	if len(args) > 0 {
		name = args[0]
	}
	switch verb {
	case "drafts", "ls":
		return h.skillDraftsListing(), nil
	case "show", "approve", "reject":
		if name == "" {
			return "", fmt.Errorf("a draft's name: %s <name>; /skill drafts lists them", verb)
		}
	default:
		return "", fmt.Errorf("unknown %q: drafts, show <name>, approve <name> [--global], reject <name>", verb)
	}
	d, ok := h.skillDraftNamed(name)
	if !ok {
		return "", fmt.Errorf("no draft %q; /skill drafts lists them", name)
	}
	switch verb {
	case "show":
		b, err := os.ReadFile(filepath.Join(d.Dir, "SKILL.md"))
		if err != nil {
			return "", err
		}
		return string(b), nil
	case "reject":
		to := filepath.Join(h.skillDraftsDir(), skillRejectedDir, d.Name)
		_ = os.RemoveAll(to) // an older rejection of the same name
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return "", err
		}
		if err := os.Rename(d.Dir, to); err != nil {
			return "", err
		}
		h.skillReviewed("rejected", d.Name, by)
		return d.Name + ": rejected; not drafted again", nil
	}
	to := h.skillApproveDir(global)
	if to == "" {
		return "", errors.New("no project here: approve --global")
	}
	to = filepath.Join(to, d.Name)
	if _, err := os.Stat(to); err == nil {
		return "", fmt.Errorf("%s exists: a skill of that name; reject the draft, or move it by hand", to)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(d.Dir, to); err != nil {
		return "", err
	}
	h.skillReviewed("approved", d.Name, by)
	return d.Name + ": approved, in " + to + "; listed by dunctl skill ls from the next request", nil
}

// skillDraftNamed finds a pending draft by name.
func (h *Harness) skillDraftNamed(name string) (SkillDraft, bool) {
	for _, d := range h.skillDrafts(false) {
		if d.Name == name {
			return d, true
		}
	}
	return SkillDraft{}, false
}

// skillApproveDir is the skill root an approved draft goes to: the
// project's .dun/skills, or $DUN_HOME/skills with global. "" when there is
// no project dir.
func (h *Harness) skillApproveDir(global bool) string {
	if global {
		return filepath.Join(DunHome(), "skills")
	}
	if dir := h.configDir(); dir != "" {
		return filepath.Join(dir, project.DunDir, "skills")
	}
	return ""
}

// skillReviewed counts a review and writes its skill_review line.
func (h *Harness) skillReviewed(outcome, name, by string) {
	h.skill.mu.Lock()
	switch {
	case outcome == "approved" && by == skillByUser:
		h.skill.stats.Approved++
	case outcome == "approved":
		h.skill.stats.AgentApproved++
	default:
		h.skill.stats.Declined++
	}
	h.skill.mu.Unlock()
	h.noteRoundEvent(RoundEvent{Kind: "skill_review", Outcome: outcome, Key: name, Cause: by})
}

// skillDraftsListing is /skill drafts.
func (h *Harness) skillDraftsListing() string {
	ds := h.skillDrafts(false)
	if len(ds) == 0 {
		msg := "skill drafts: none"
		if !h.skillOn() {
			msg += " — skill extraction is off (skills.extract in dun.json: churn or task)"
		}
		return msg
	}
	var b strings.Builder
	fmt.Fprintf(&b, "skill drafts — %d, not loaded until approved:", len(ds))
	for _, d := range ds {
		fmt.Fprintf(&b, "\n  %s  %s", d.Name, d.Description)
		if d.Extracted != "" {
			fmt.Fprintf(&b, " · %s", d.Extracted)
		}
	}
	b.WriteString("\n/skill show <name> to read one, /skill approve <name> [--global] to use it, /skill reject <name> to drop it")
	return b.String()
}
