package acpgw

// The outbox (docs/dun-acp.md "Outbox"; aw4 i_1ma15bffm9jz6fsjxxpsjq;
// internal/outbox). What goes out as the person is an outbox item, an ask
// of kind outbox on a plan step (the gateway's own or dund's), approved by
// the person here, in the desk. The gateway is where the approval is
// recorded, because it is where the publishing calls pass: each mcpx call
// an agent makes (sessionBackend.Call) goes through the gate first.
//
//	POST /plans/revise   {id, text} → {rev}: the person's edit of a text item, one revision more
//
// An approval (POST /plans/answer on an outbox ask, approve) is recorded
// pending before the answer goes to the owner's host: its id, the text as
// approved (the last revision) or the draft's link and version; the answer
// carries the id and the text, so the owner is told what to publish and
// with which id; once the host took it the approval is usable, and when
// it did not, it is dropped (the ask stays open).
//
// The id travels in the call's arguments, as "_outbox", which the gate
// takes out before the call goes on: an mcpx call is `dunctl mcp call
// <server> <tool>` with its arguments, and has no _meta of its own, so an
// argument is what every agent can send on that path. The server never
// sees it.
//
// The gate applies while the session's outbox is on (outboxtoggle.go).
// An inline server is then handed to the agent through the gateway's
// gated proxy (outboxproxy.go); dun's engine runs the same gate on its
// own calls (harness/outbox.go), given the approval in the answer. What
// the gate still cannot see is the servers an ACP agent's own MCP config
// holds: an outbox ask's row says so (ungated), and the desk shows it on
// the item.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/outbox"
	"github.com/iodesystems/dun/proto"
)

// outboxHub is the gate and its record, opened on first use (the home is
// set after the server is made).
type outboxHub struct {
	home func() string
	once sync.Once
	gate *outbox.Gate
}

func newOutboxHub(home func() string) *outboxHub { return &outboxHub{home: home} }

// get is the gate, its store in <home>/outbox.json (none: in memory).
func (h *outboxHub) get() *outbox.Gate {
	h.once.Do(func() {
		p := ""
		if home := h.home(); home != "" {
			p = filepath.Join(home, "outbox.json")
		}
		h.gate = &outbox.Gate{Rules: outbox.Defaults(), Store: outbox.Open(p)}
	})
	return h.gate
}

// store is the record.
func (h *outboxHub) store() *outbox.Store { return h.get().Store }

// askNamed is ask id as /plans lists it: the gateway's own or dund's.
func (s *Server) askNamed(ctx context.Context, id string) (proto.StepAsk, bool) {
	for _, a := range s.tasks.listing().Asks {
		if a.ID == id {
			return a, true
		}
	}
	if l, ok := s.dundPlans(ctx); ok {
		for _, a := range l.Asks {
			if a.ID == id {
				return a, true
			}
		}
	}
	return proto.StepAsk{}, false
}

// outboxApprove readies an outbox approval of ask a for its host: the
// approval recorded pending, its id and text in b. told settles it once
// the host answered (ok: the owner was told).
func (s *Server) outboxApprove(a proto.StepAsk, b *proto.PlanAnswer) (told func(ok bool)) {
	st := s.outbox.store()
	it := *a.Outbox
	rev := 0
	if it.Mode == "text" {
		it.Text, rev = st.Shown(a.ID, it.Text)
	}
	ap := st.Approve(outbox.Approval{Ask: a.ID, Session: a.Session, OutboxItem: it, Rev: rev})
	b.Item, b.Rev, b.Text = ap.ID, rev, ""
	if it.Mode == "text" {
		b.Text = it.Text
	}
	return func(ok bool) { st.Told(ap.ID, ok) }
}

// outboxAnswer is what POST /plans/answer does first on ask b.ID: an
// outbox approval readied (told settles it), the fields only the gate sets
// cleared on anything else.
func (s *Server) outboxAnswer(ctx context.Context, b *proto.PlanAnswer) (told func(ok bool), err error) {
	b.Item, b.Text, b.Rev = "", "", 0
	if b.Reject || b.Approve == nil || !*b.Approve {
		return nil, nil
	}
	a, ok := s.askNamed(ctx, b.ID)
	if !ok || a.Kind != proto.AskOutbox {
		return nil, nil
	}
	if a.Outbox == nil {
		return nil, errors.New("this outbox ask has no item")
	}
	return s.outboxApprove(a, b), nil
}

// servePlansRevise serves POST /plans/revise {id, text}: the person's
// edit of a text item's words, one revision more.
func (s *Server) servePlansRevise(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return
	}
	var b struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 512<<10)).Decode(&b) != nil || b.ID == "" || strings.TrimSpace(b.Text) == "" {
		http.Error(w, "{id, text}", http.StatusBadRequest)
		return
	}
	a, ok := s.askNamed(r.Context(), b.ID)
	switch {
	case !ok:
		http.Error(w, "no such ask: it was answered, or its step moved on", http.StatusNotFound)
		return
	case a.Kind != proto.AskOutbox || a.Outbox == nil || a.Outbox.Mode != "text":
		http.Error(w, "only an outbox text item's words are edited here (a draft is edited where it lives)", http.StatusConflict)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rev": s.outbox.store().Revise(a.ID, a.Outbox.Text, b.Text)})
}

// outboxRow fills an outbox ask's row: its item, the text as the person
// sees it now (their last revision), and what the gate cannot see of its
// session's calls.
func (s *Server) outboxRow(row *askRow, a proto.StepAsk) {
	if a.Outbox == nil {
		return
	}
	it := *a.Outbox
	row.Outbox = &outboxRow{Mode: it.Mode, To: it.To, InReplyTo: it.InReplyTo, Link: it.Link, Version: it.Version, Text: it.Text}
	if it.Mode == "text" {
		row.Outbox.Text, row.Outbox.Rev = s.outbox.store().Shown(a.ID, it.Text)
		if row.Outbox.Rev > 0 {
			row.Outbox.Original = it.Text
		}
	}
	row.Outbox.Ungated = s.ungated(row.planSession, s.tasks.hasAsk(a.ID))
}

// outboxRow is an outbox item as the desk shows it.
type outboxRow struct {
	Mode      string `json:"mode"`
	To        string `json:"to"`
	InReplyTo string `json:"inReplyTo,omitempty"`
	Link      string `json:"link,omitempty"`
	Version   string `json:"version,omitempty"`
	Text      string `json:"text,omitempty"`
	// Rev is the person's revision shown (0: the owner's words), Original
	// the owner's words when Rev > 0.
	Rev      int    `json:"rev,omitempty"`
	Original string `json:"original,omitempty"`
	// Ungated is what of its session's MCP calls the gate does not see,
	// in words ("" it sees them all).
	Ungated []string `json:"ungated,omitempty"`
}

// ungated is what the gate does not see of session p's calls, in words
// (outboxtoggle.go, outboxproxy.go): with its outbox off, nothing is
// gated; dun's engine gates its own calls (harness/outbox.go), and a
// session of the gateway's own (gateways) has its mcpx calls and its
// inline servers gated here; what an ACP agent's own MCP config holds
// it reaches itself.
func (s *Server) ungated(p planSession, gateways bool) []string {
	if !s.sessionOutbox(p.Agent, p.SessionID) {
		return []string{"the outbox is off for this session: no publish gate checks its calls"}
	}
	a := s.agent(p.Agent)
	if a == nil || a.isDun() {
		return nil // dun's engine runs the gate on its own calls
	}
	if !gateways {
		return []string{"a session this gateway does not host: its calls do not pass this gateway's gate"}
	}
	return []string{"the agent's own MCP servers (its own config): it reaches them itself"}
}
