package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
)

// A worn skill (Carl 2026-12-15: "the agents can wear a skill on
// themselves with dunctl skill blah"; docs/sessions.md "Skills"). `dunctl
// skill use <name>` puts the skill's text into the session's system prompt,
// where it stays until `dunctl skill drop <name>`: a compaction folds the
// conversation, never the system prompt, and the names are kept beside the
// session's log (<session>.skills-worn.json), so a resumed session wears
// them again. The person sees each change as a line (OnSkillNote) and the
// worn skills in /skill's list (the catalog's worn). A sub-agent starts
// wearing the skills `dunctl agent run --skill` names (Config.WearSkills).
//
// The person's /<name> keeps its meaning, the turn that uses the skill
// once (SkillUse): what a person asks for one turn is not the session's
// standing instruction.
//
// The text is read when the system prompt is built and kept until a skill
// on disk changes (CheckSkills), so a rebuild does not read every worn
// skill again; an edited skill is worn as it is now.

// wornMax bounds the worn skills' text together: each is clipped at
// skillBodyMax already, and the system prompt rides every request.
const wornMax = 2 * skillBodyMax

// wornFile is the session's worn-skills record, beside its log; "" for a
// session with no log.
func (h *Harness) wornFile() string {
	if h.cfg.SessionFile == "" {
		return ""
	}
	return strings.TrimSuffix(h.cfg.SessionFile, ".jsonl") + ".skills-worn.json"
}

type wornRecord struct {
	Skills []string `json:"skills"`
}

// loadWorn reads the record, then adds the skills the config starts the
// session wearing (a sub-agent's --skill), and writes it back if they
// added any. Called in Start, before the first system prompt.
func (h *Harness) loadWorn() {
	var names []string
	if p := h.wornFile(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			var r wornRecord
			if json.Unmarshal(b, &r) == nil {
				names = r.Skills
			}
		}
	}
	added := false
	for _, n := range h.cfg.WearSkills {
		if n = strings.TrimSpace(n); n != "" && !slices.Contains(names, n) {
			names, added = append(names, n), true
		}
	}
	h.wornMu.Lock()
	h.worn = names
	h.wornMu.Unlock()
	if added {
		h.saveWorn(names)
	}
}

// saveWorn writes the record; none worn removes it.
func (h *Harness) saveWorn(names []string) {
	p := h.wornFile()
	if p == "" {
		return
	}
	if len(names) == 0 {
		_ = os.Remove(p)
		return
	}
	b, _ := json.MarshalIndent(wornRecord{Skills: names}, "", "  ")
	_ = fsutil.WriteAtomic(p, append(b, '\n'), 0o644)
}

// WornSkills is the skills the session wears, in the order put on.
func (h *Harness) WornSkills() []string {
	h.wornMu.Lock()
	defer h.wornMu.Unlock()
	return slices.Clone(h.worn)
}

// wears reports whether the session wears name.
func (h *Harness) wears(name string) bool {
	h.wornMu.Lock()
	defer h.wornMu.Unlock()
	return slices.Contains(h.worn, name)
}

// wearable finds a skill the model may wear: in reach, on, not the
// person's alone.
func (h *Harness) wearable(name string) (Skill, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Skill{}, errors.New("a skill name: dunctl skill use <name>; dunctl skill ls lists them")
	}
	for _, s := range h.Skills() {
		if s.Name != name {
			continue
		}
		if !h.skillAllowed(s.Name) {
			return Skill{}, fmt.Errorf("the skill %s is switched off (the user can turn it on with /skill on %s)", s.Name, s.Name)
		}
		if s.UserOnly {
			return Skill{}, fmt.Errorf("the skill %s is the user's to start (disable-model-invocation): only the user runs it, with /%s", s.Name, s.Name)
		}
		return s, nil
	}
	var names []string
	for _, k := range h.enabledSkills() {
		if !k.UserOnly {
			names = append(names, k.Name)
		}
	}
	return Skill{}, fmt.Errorf("no skill %q (have: %s)", name, strings.Join(names, ", "))
}

// wear puts a skill on: its text is the result (the system prompt carries
// it from the next turn on). Wearing one already worn says so and gives
// the text again.
func (h *Harness) wear(ctx context.Context, name string) (string, error) {
	s, err := h.wearable(name)
	if err != nil {
		return "", err
	}
	body, err := h.skillShow(ctx, s.Name)
	if err != nil {
		return "", err
	}
	if h.wears(s.Name) {
		return "You wear the skill " + s.Name + " already (dunctl skill drop " + s.Name + " takes it off). Its text:\n\n" + body, nil
	}
	total := len(body)
	for _, n := range h.WornSkills() {
		total += len(h.wornText(ctx, n))
	}
	if total > wornMax {
		return "", fmt.Errorf("the worn skills' text would be %d KB, over %d KB: drop one first (dunctl skill drop <name>; dunctl skill ls marks the worn)", total>>10, wornMax>>10)
	}
	h.wornMu.Lock()
	h.worn = append(h.worn, s.Name)
	names := slices.Clone(h.worn)
	h.wornMu.Unlock()
	h.saveWorn(names)
	h.wornChanged("wearing the skill " + s.Name + ": in the instructions until dunctl skill drop " + s.Name)
	return "You wear the skill " + s.Name + " now: its text is in your instructions from your next turn on, and stays there " +
		"(through compaction and resume) until `dunctl skill drop " + s.Name + "`. Follow it. Its text:\n\n" + body, nil
}

// unwear takes a skill off.
func (h *Harness) unwear(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("a skill name: dunctl skill drop <name>")
	}
	h.wornMu.Lock()
	i := slices.Index(h.worn, name)
	if i < 0 {
		worn := strings.Join(h.worn, ", ")
		h.wornMu.Unlock()
		if worn == "" {
			worn = "none"
		}
		return "", fmt.Errorf("you do not wear the skill %s (worn: %s)", name, worn)
	}
	h.worn = slices.Delete(h.worn, i, i+1)
	names := slices.Clone(h.worn)
	h.wornMu.Unlock()
	h.saveWorn(names)
	h.wornChanged("took off the skill " + name)
	return "Took off the skill " + name + ": its text leaves your instructions from your next turn on.", nil
}

// wornChanged rebuilds the system prompt (at the turn's end when one runs)
// and tells the person.
func (h *Harness) wornChanged(msg string) {
	h.applyTools()
	if h.cfg.OnSkillNote != nil {
		h.cfg.OnSkillNote(msg)
	}
}

// wornText is a worn skill's text for the system prompt, kept until a
// skill on disk changes.
func (h *Harness) wornText(ctx context.Context, name string) string {
	h.wornMu.Lock()
	t, ok := h.wornCache[name]
	h.wornMu.Unlock()
	if ok {
		return t
	}
	if _, err := h.wearable(name); err != nil {
		return "" // not cached: it may come back
	}
	t, err := h.skillShow(ctx, name)
	if err != nil {
		return ""
	}
	h.wornMu.Lock()
	if h.wornCache == nil {
		h.wornCache = map[string]string{}
	}
	h.wornCache[name] = t
	h.wornMu.Unlock()
	return t
}

// forgetWornText drops the kept texts: a skill on disk changed.
func (h *Harness) forgetWornText() {
	h.wornMu.Lock()
	h.wornCache = nil
	h.wornMu.Unlock()
}

// wornBlock is the system prompt's worn skills: each one's text, or why
// it is not there.
func (h *Harness) wornBlock() string {
	names := h.WornSkills()
	if len(names) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second) // an MCP server's skill
	defer cancel()
	var b strings.Builder
	b.WriteString("\n\nSkills you wear: follow each in everything you do until you take it off with `dunctl skill drop <name>`.")
	for _, n := range names {
		t := h.wornText(ctx, n)
		if t == "" {
			why := "it is no longer in reach"
			if _, err := h.wearable(n); err != nil {
				why = err.Error()
			}
			fmt.Fprintf(&b, "\n\n<skill name=%q>\nNot loaded: %s. `dunctl skill drop %s` takes it off.\n</skill>", n, why, n)
			continue
		}
		fmt.Fprintf(&b, "\n\n<skill name=%q>\n%s\n</skill>", n, strings.TrimSpace(t))
	}
	return b.String()
}

// stepSkills checks a plan step's skills (planfile.MetaSkills): each one
// in reach, on and the model's to wear, as a sub-agent will wear it. The
// names, trimmed and each once, in order; the first that is not wearable
// is the error.
func (h *Harness) stepSkills(names []string) ([]string, error) {
	var out []string
	for _, n := range names {
		if n = strings.TrimSpace(n); n == "" || slices.Contains(out, n) {
			continue
		}
		if _, err := h.wearable(n); err != nil {
			return nil, fmt.Errorf("skills: %w", err)
		}
		out = append(out, n)
	}
	return out, nil
}

// DropSkill is the person's /skill drop <name> (cmd/dun/skillcmd.go): the
// skill leaves the session's instructions from its next turn on. The
// answer is the person's line, so no OnSkillNote line beside it; the
// caller sends the catalog again, whose worn marks follow.
func (h *Harness) DropSkill(name string) (string, error) {
	name = strings.TrimSpace(name)
	h.wornMu.Lock()
	worn := slices.Clone(h.worn)
	i := slices.Index(h.worn, name)
	if i >= 0 {
		h.worn = slices.Delete(h.worn, i, i+1)
		worn = slices.Clone(h.worn)
	}
	h.wornMu.Unlock()
	if i < 0 {
		list := strings.Join(worn, ", ")
		if list == "" {
			return "", errors.New("the agent wears no skill (dunctl skill use puts one on)")
		}
		if name == "" {
			return "", errors.New("which skill: /skill drop <name> (worn: " + list + ")")
		}
		return "", fmt.Errorf("the agent does not wear the skill %s (worn: %s)", name, list)
	}
	h.saveWorn(worn)
	h.applyTools()
	// The model put it on (or a dispatch did) and would wear it again on
	// its own reading of the old result: it is told, with its next turn.
	h.AsideWith("[skill] The user took off the skill "+name+": it is no longer in your instructions. "+
		"Do not put it on again (dunctl skill use) unless the user asks.", AsideOpts{Key: "skill-drop-" + name, Tag: "skill"})
	return "took off the skill " + name + ": it leaves the agent's instructions from its next turn on", nil
}
