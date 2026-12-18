package acp

import (
	"encoding/json"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// dund's word on a config edit (proto.ConfigReload; docs/sessions-and-dund.md
// "Config edits") over ACP: a session_info_update whose _meta carries it
// under configKey, which a client that does not know the key ignores. The
// desk shows waiting as a quiet line ("config changed · restarts when
// idle", or "· restarts after your answer" when a question to the person
// holds it: asking), error as one too, and a restart as a line in the
// conversation.

// configKey is the _meta key of a session_info_update that carries it.
const configKey = "dun/config"

// configMeta is that key's value. Restarted is said live only: a snapshot's
// (the last state) is history, which the editor has or does not.
type configMeta struct {
	Waiting   bool   `json:"waiting,omitempty"`
	Asking    bool   `json:"asking,omitempty"` // it waits on the person's answer
	Restarted bool   `json:"restarted,omitempty"`
	Error     string `json:"error,omitempty"`
}

// onConfigReload passes dund's config_reload on; snap: from a snapshot.
// Before session/new's response the editor drops a session's updates: the
// state is held (not a restart: that is news only live) and sent with the
// first prompt (heldConfig), as the phases are.
func (s *session) onConfigReload(p *proto.ConfigReload, snap bool) {
	m := configMeta{Waiting: p.Waiting, Asking: p.Asking, Restarted: p.Restarted && !snap, Error: p.Error}
	s.mu.Lock()
	if !s.cfgLive {
		m.Restarted = false
		s.configHeld = &m
		s.mu.Unlock()
		return
	}
	s.configHeld = nil
	s.mu.Unlock()
	s.sendConfig(m)
}

// heldConfig sends the state held back before the response, once.
func (s *session) heldConfig() {
	s.mu.Lock()
	m := s.configHeld
	s.configHeld = nil
	s.mu.Unlock()
	if m != nil {
		s.sendConfig(*m)
	}
}

func (s *session) sendConfig(m configMeta) {
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	s.update(sdk.SessionUpdate{SessionInfoUpdate: &sdk.SessionSessionInfoUpdate{
		Meta: sdk.PatchSet(sdk.Meta{configKey: json.RawMessage(b)}),
	}})
}
