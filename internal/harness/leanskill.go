package harness

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/internal/ctl"
)

// `dunctl skill ls|show` (docs/lean.md "Skills"): lean has no skill tool, so
// the model lists and loads skills through bash. Same sources, switches and
// loader as the skill tool (skills.go loadSkill); nothing rides the prompt
// but one line naming the two commands.

type skillParams struct {
	Name string `json:"name"`
}

// leanSkillHandlers registers skill.ls, skill.show and skill.drafts.
func (h *Harness) leanSkillHandlers(srv *ctl.Server) {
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
	srv.Handle("skill.ls", handler(func(_ context.Context, h *Harness, _ skillParams) (string, error) {
		return h.leanSkillLs(), nil
	}))
	srv.Handle("skill.show", handler(func(ctx context.Context, h *Harness, p skillParams) (string, error) {
		return h.leanSkillShow(ctx, p.Name)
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
// /skill, an ACP editor's /<name>): lean has no skill tool, so it names the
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

// leanSkillLs is one "name: description" line per skill that is on and not
// the user's alone.
func (h *Harness) leanSkillLs() string {
	var b strings.Builder
	for _, s := range h.enabledSkills() {
		if s.UserOnly {
			continue
		}
		b.WriteString(s.Name + ": " + skillDesc(s.Description) + "\n")
	}
	if b.Len() == 0 {
		return "No skills."
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// leanSkillShow is the skill's text, then the paths of its other files.
func (h *Harness) leanSkillShow(ctx context.Context, name string) (string, error) {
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
