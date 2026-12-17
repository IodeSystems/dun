package harness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/workstyle"
)

// The session's mode (docs/modes-plan.md "Modes", docs/acp.md "Modes"):
// research, thesis, grilling or execute, what the agent is doing, not what
// it may do. A profile's modes (workstyle.Modes): task-driver has the four,
// vanilla none. The mode is a hint kept in the session's state: nothing is
// hidden, refused or gated by it, and the system prompt does not change
// with it (the prompt cache). The model switches with `dunctl mode
// <name>`; the person with ACP session/set_mode (the control "mode");
// either is reported (Config.OnMode, the settings event's mode), and
// kept beside the session (<session>.mode) so a resume has it.

type modeState struct {
	mu     sync.Mutex
	mode   string
	loaded bool
}

// modeFile is the sidecar.
func modeFile(sessionFile string) string {
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".mode"
}

// Profile is the session's work-style profile.
func (h *Harness) Profile() string {
	n, err := workstyle.Named(h.root().cfg.Profile)
	if err != nil {
		return workstyle.Default
	}
	return n
}

// Modes are the session's profile's modes (none for vanilla).
func (h *Harness) Modes() []workstyle.Mode { return workstyle.Modes(h.root().cfg.Profile) }

// Mode is the session's mode: "" when its profile has none.
func (h *Harness) Mode() string {
	r := h.root()
	if len(r.Modes()) == 0 {
		return ""
	}
	m := &r.mode
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.loaded {
		m.loaded = true
		if f := r.cfg.SessionFile; f != "" {
			if b, err := os.ReadFile(modeFile(f)); err == nil {
				if n, err := workstyle.ModeNamed(r.cfg.Profile, string(b)); err == nil {
					m.mode = n
				}
			}
		}
	}
	if m.mode == "" {
		return workstyle.DefaultMode(r.cfg.Profile)
	}
	return m.mode
}

// SetMode switches the session's mode to name (one of its profile's): the
// mode it is now, and whether it changed. An unknown name, or a profile
// with no modes, is an error that names what there is.
func (h *Harness) SetMode(name string) (string, bool, error) {
	r := h.root()
	n, err := workstyle.ModeNamed(r.cfg.Profile, name)
	if err != nil {
		return "", false, err
	}
	was := r.Mode() // loads the sidecar
	if n == was {
		return n, false, nil
	}
	r.mode.mu.Lock()
	r.mode.mode = n
	r.mode.mu.Unlock()
	if f := r.cfg.SessionFile; f != "" {
		_ = fsutil.WriteAtomic(modeFile(f), []byte(n), 0o600)
	}
	if r.cfg.OnMode != nil {
		r.cfg.OnMode(n)
	}
	return n, true, nil
}

// modeShow is bare `dunctl mode`: the mode and the others.
func (h *Harness) modeShow() (string, error) {
	ms := h.Modes()
	if len(ms) == 0 {
		_, err := workstyle.ModeNamed(h.root().cfg.Profile, "")
		return "", err
	}
	cur := h.Mode()
	var b strings.Builder
	b.WriteString("Mode: " + cur + ". The modes:")
	for _, m := range ms {
		mark := "  "
		if m.ID == cur {
			mark = "> "
		}
		b.WriteString("\n" + mark + m.ID + ": " + m.Desc)
	}
	b.WriteString("\nSwitch: dunctl mode <name>. A hint: it changes nothing you may do.")
	return b.String(), nil
}

// modeHandler is `dunctl mode [name]`: the session's, from its root or a
// sub-agent (a sub-agent's switch is its parent session's mode).
func (h *Harness) modeHandler(srv *ctl.Server) {
	srv.Handle("mode", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		ch, _ := c.Ref.(*Harness)
		if ch == nil {
			return nil, errors.New("no session for this token")
		}
		var p struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(raw, &p)
		if strings.TrimSpace(p.Name) == "" {
			out, err := ch.modeShow()
			if err != nil {
				return nil, err
			}
			return text(out), nil
		}
		n, changed, err := ch.SetMode(p.Name)
		if err != nil {
			return nil, err
		}
		if !changed {
			return text("Mode: " + n + " already."), nil
		}
		return text("Mode: " + n + "."), nil
	})
}
