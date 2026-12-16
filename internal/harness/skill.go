package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/internal/ctl"
)

// `dunctl skill ls|show|use|drop` (docs/sessions.md "Skills"): dun has no
// skill tool, so the model lists and loads skills through bash. Same
// sources, switches and loader as the skill tool (skills.go loadSkill);
// nothing rides the prompt but one line naming ls and show, and the text
// of the skills the session wears (skillwear.go).

type skillParams struct {
	Name string `json:"name"`
	All  bool   `json:"all"`
}

// skillHandlers registers skill.ls, skill.show and skill.drafts.
func (h *Harness) skillHandlers(srv *ctl.Server) {
	handler := func(f func(ctx context.Context, h *Harness, p skillParams) (string, error)) ctl.Handler {
		return func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
			ch, _ := c.Ref.(*Harness)
			if ch == nil {
				return nil, errors.New("no session for this token")
			}
			var p skillParams
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
			}
			out, err := f(ctx, ch, p)
			if err != nil {
				return nil, err
			}
			return text(out), nil
		}
	}
	srv.Handle("skill.ls", handler(func(_ context.Context, h *Harness, p skillParams) (string, error) {
		if p.All {
			return h.skillLsAll(), nil
		}
		return h.skillLs(), nil
	}))
	// Wearing a skill (skillwear.go).
	srv.Handle("skill.use", handler(func(ctx context.Context, h *Harness, p skillParams) (string, error) {
		return h.wear(ctx, p.Name)
	}))
	srv.Handle("skill.drop", handler(func(_ context.Context, h *Harness, p skillParams) (string, error) {
		return h.unwear(p.Name)
	}))
	srv.Handle("skill.show", handler(func(ctx context.Context, h *Harness, p skillParams) (string, error) {
		return h.skillShow(ctx, p.Name)
	}))
	// The drafts (skilldrafts.go): the main session's listing only.
	// Approving and rejecting are the person's (/skill approve|reject).
	srv.Handle("skill.drafts", handler(func(_ context.Context, h *Harness, _ skillParams) (string, error) {
		if h.parent != nil {
			return "", errors.New("skill drafts are the main session's")
		}
		return h.skillDraftsListing(), nil
	}))
}

// SkillUse is the message a person's /skill <name> [text] sends (the TUI's
// /skill, an ACP editor's /<name>): dun has no skill tool, so it names the
// command that loads the skill. A user-only skill loads the same way: the
// person asked for it.
func SkillUse(name, text string) string {
	msg := "Use the skill " + name + " (run `dunctl skill show " + name + "` first)"
	if text = strings.TrimSpace(text); text != "" {
		return msg + ": " + text
	}
	return msg + "."
}

// SkillOn reports whether the skill is switched on (/skill on|off).
func (h *Harness) SkillOn(name string) bool { return h.skillAllowed(name) }

// skillLs is one "name: description" line per skill that is on and not
// the user's alone.
func (h *Harness) skillLs() string {
	var b strings.Builder
	for _, s := range h.enabledSkills() {
		if s.UserOnly {
			continue
		}
		b.WriteString(s.Name + ": " + skillDesc(s.Description))
		if h.wears(s.Name) {
			b.WriteString(" (worn)")
		}
		b.WriteString("\n")
	}
	if b.Len() == 0 {
		return "No skills."
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// skillLsAll is every skill in reach, each with its state (on, off, the
// user's alone, worn) and where it is from, then every SKILL.md that is
// not a skill here and why.
func (h *Harness) skillLsAll() string {
	var b strings.Builder
	for _, s := range h.Skills() {
		var state []string
		if !h.skillAllowed(s.Name) {
			state = append(state, "off (the user's /skill off)")
		}
		if s.UserOnly {
			state = append(state, "the user's to start")
		}
		if h.wears(s.Name) {
			state = append(state, "worn")
		}
		if len(state) == 0 {
			state = append(state, "on")
		}
		fmt.Fprintf(&b, "%s: %s · %s · %s\n", s.Name, strings.Join(state, ", "), firstNonEmptyStr(s.Root, s.Source), skillDesc(s.Description))
	}
	if b.Len() == 0 {
		b.WriteString("No skills.\n")
	}
	if sk := h.SkippedSkills(); len(sk) > 0 {
		fmt.Fprintf(&b, "\nSkipped (%d):\n", len(sk))
		for _, s := range sk {
			b.WriteString(s.String() + "\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// skillShow is the skill's text, then the paths of its other files.
func (h *Harness) skillShow(ctx context.Context, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("a skill name: dunctl skill show <name>; dunctl skill ls lists them")
	}
	out := h.loadSkill(ctx, name, "")
	if msg, bad := strings.CutPrefix(out, "ERROR: "); bad {
		return "", errors.New(msg)
	}
	for _, s := range h.Skills() {
		if s.Name != name || s.Server != "" {
			continue
		}
		var files []string
		for _, f := range skillFiles(s.Dir) {
			if f != "SKILL.md" {
				files = append(files, filepath.Join(s.Dir, filepath.FromSlash(f)))
			}
		}
		if len(files) > 0 {
			out += "\n\nFiles:\n" + strings.Join(files, "\n")
		}
	}
	return out, nil
}
