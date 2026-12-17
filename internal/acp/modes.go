package acp

import (
	"context"
	"errors"
	"slices"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/workstyle"
	"github.com/iodesystems/dun/proto"
)

// Session modes (docs/acp.md "Modes", docs/modes-plan.md "Modes"): a
// task-driver session's research, thesis, grilling and execute, as ACP
// session modes. The engine owns the mode (harness/mode.go) and says it in
// its settings event; session/new and session/load list the modes,
// session/set_mode sends the control "mode", and a switch the model made
// (dunctl mode) is a current_mode_update. A vanilla session lists none.
// The mode is a hint: nothing the bridge shows or hides depends on it.

// modesState is what the mode list is made from: the profile the bridge
// guessed before the engine's settings came (guessProfile), the mode the
// editor was told last, and the set_modes under way.
type modesState struct {
	guess   string
	sent    string
	live    bool
	setting int
	errs    chan string // the engine's refusal of a set_mode under way
}

// guessProfile is a session's profile before its engine says: a new one's
// --profile, else the person's default (config.json's profile; the engine
// reads DUN_PROFILE too, from dund's environment, which the bridge does
// not see); a loaded one's meta.
func guessProfile(cwd, resume string, extra []string) string {
	if resume != "" {
		if p := harness.LoadSessionMeta(cwd, resume).Profile; p != "" {
			n, _ := workstyle.Named(p)
			return n
		}
		return workstyle.Default
	}
	if i := slices.Index(extra, "--profile"); i >= 0 && i+1 < len(extra) {
		return extra[i+1]
	}
	if p := dunconfig.LoadConfigFile(dunconfig.ConfigPath()).Profile; p != "" {
		if n, err := workstyle.Named(p); err == nil {
			return n
		}
	}
	return workstyle.Default
}

// modeNow is the profile and the mode as the bridge knows them; s.mu is
// held.
func (s *session) modeNow() (profile, mode string) {
	profile = s.modes.guess
	if st := s.cfg.settings; st != nil && st.Profile != "" {
		profile, mode = st.Profile, st.Mode
	}
	if mode == "" {
		mode = workstyle.DefaultMode(profile)
	}
	return profile, mode
}

// modeList is the session's modes for a session/new or load response (nil:
// none, vanilla); from now on a change is a current_mode_update.
func (s *session) modeList() *sdk.SessionModeState {
	s.mu.Lock()
	defer s.mu.Unlock()
	profile, cur := s.modeNow()
	ms := workstyle.Modes(profile)
	if len(ms) == 0 {
		return nil
	}
	out := &sdk.SessionModeState{CurrentModeId: sdk.SessionModeId(cur)}
	for _, m := range ms {
		d := m.Desc
		out.AvailableModes = append(out.AvailableModes, sdk.SessionMode{Id: sdk.SessionModeId(m.ID), Name: m.Name, Description: &d})
	}
	s.modes.sent, s.modes.live = cur, true
	return out
}

// modeChanged is told of each settings event (onConfig): the model's
// switch goes to the editor as a current_mode_update, unless a set_mode
// is under way, whose response says it. s.mu is held; the update to send
// is returned.
func (s *session) modeChanged() *sdk.SessionUpdate {
	if !s.modes.live || s.modes.setting > 0 {
		return nil
	}
	profile, cur := s.modeNow()
	if len(workstyle.Modes(profile)) == 0 || cur == s.modes.sent {
		return nil
	}
	s.modes.sent = cur
	return &sdk.SessionUpdate{CurrentModeUpdate: &sdk.SessionCurrentModeUpdate{CurrentModeId: sdk.SessionModeId(cur)}}
}

// modeReply takes the engine's answer to the control "mode": a refusal
// goes to the set_mode that waits.
func (s *session) modeReply(ev *proto.ControlEvent) {
	if ev.Action != "error" {
		return
	}
	s.mu.Lock()
	ch := s.modes.errs
	s.mu.Unlock()
	if ch != nil {
		select {
		case ch <- ev.Message:
		default:
		}
	}
}

// setMode is session/set_mode: the control "mode", then a wait for the
// engine's settings to say it.
func (s *session) setMode(ctx context.Context, id string) error {
	s.mu.Lock()
	profile, cur := s.modeNow()
	s.mu.Unlock()
	want, err := workstyle.ModeNamed(profile, id)
	if err != nil {
		return sdk.NewInvalidParams(map[string]any{"error": err.Error(), "modeId": id})
	}
	if want == cur {
		return nil
	}
	errs := make(chan string, 1)
	s.mu.Lock()
	s.modes.setting++
	s.modes.errs = errs
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.modes.setting--
		s.modes.errs = nil
		if _, now := s.modeNow(); now == want {
			s.modes.sent = want // the response says it: no update for it
		}
		s.mu.Unlock()
	}()
	if err := s.send("", &proto.ControlCmd{ID: "mode", Action: want}); err != nil {
		return err
	}
	deadline := time.After(setWait)
	for {
		s.mu.Lock()
		_, now := s.modeNow()
		ok := s.cfg.settings != nil && now == want
		wake := s.cfgWake
		s.mu.Unlock()
		if ok {
			return nil
		}
		select {
		case <-wake:
		case msg := <-errs:
			return sdk.NewInternalError(map[string]any{"error": msg, "modeId": id})
		case <-deadline:
			return sdk.NewInternalError(map[string]any{"error": "dun did not report the new mode in " + setWait.String(), "modeId": id})
		case <-ctx.Done():
			return ctx.Err()
		case <-s.ctx.Done():
			return errors.New("the editor's connection ended")
		}
	}
}
