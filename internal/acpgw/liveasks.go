package acpgw

// Live asks (docs/decisions.md "One ask"; docs/dun-acp.md "Plans and asks
// in the desk"): an agent's request held open on a session now, a
// session/request_permission (a tool's permission, dun's file access, a
// loop's gate) or an elicitation/create form (dun's own questions), is an
// ask like a kept one: it belongs to the session that asked, shows as a
// card in its chat and in the Asks (and so on the phone), and an answer
// from any of them is the request's one answer. The first answer wins
// (fromDesk) and the request is withdrawn from every other desk (settle:
// $/cancel_request), so it clears everywhere. It lives as long as the
// request does: it is not kept across a restart, because the agent that
// asked waits on it in its turn and dies with its process.
//
// Its id is "live:<agent>:<the gateway's request id>"; its kind is
// approve for a permission and clarify for a form.

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// livePrefix starts a live ask's id.
const livePrefix = "live:"

// liveRow is a live ask's request as the desk got it.
type liveRow struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// liveAnswer is POST /plans/answer's body: a kept ask's answer, or for a
// live one the request's result as the desk's card makes it (a
// permission's outcome, a form's action and content); a reject (or an
// approve, of a permission) is made here when it has none.
type liveAnswer struct {
	proto.PlanAnswer
	Result json.RawMessage `json:"result,omitempty"`
	// Items: a session review's items approved, by number (reviewprops.go).
	Items []int `json:"items,omitempty"`
	// Report: a harness review's report, sent by the person (reviewprops.go).
	Report *reviewReport `json:"report,omitempty"`
}

func isLive(id string) bool { return strings.HasPrefix(id, livePrefix) }

// isLiveAsk reports whether r is shown as a live ask: a session's
// permission or form.
func (r *inReq) isLiveAsk() bool {
	m := r.m.method()
	return r.sid != "" && (m == methodPermission || m == methodElicit)
}

// asksOpen reports whether session sid holds a live ask open. a.mu is
// held.
func (a *Agent) asksOpen(sid string) bool {
	for _, r := range a.in {
		if r.sid == sid && r.isLiveAsk() && r.proposal == "" { // a proposal waits on no turn
			return true
		}
	}
	return false
}

// liveAsks are the requests the agents hold open on a session now, as ask
// rows, the oldest first.
func (s *Server) liveAsks() []askRow {
	var out []askRow
	for _, a := range s.agentList() {
		if a == nil {
			continue
		}
		a.mu.Lock()
		for k, r := range a.in {
			if r.sid == "" {
				continue
			}
			row, ok := liveAskRow(a, k, r)
			if ok {
				out = append(out, row)
			}
		}
		a.mu.Unlock()
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out
}

// liveAskRow is request r (key k) of a's as an ask row; a.mu is held.
func liveAskRow(a *Agent, k string, r *inReq) (askRow, bool) {
	if r.proposal != "" {
		return askRow{}, false // its kept ask is the row (proposalperm.go)
	}
	method := r.m.method()
	var p struct {
		Message  string `json:"message"`
		ToolCall struct {
			Title string `json:"title"`
		} `json:"toolCall"`
		Options []struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"options"`
	}
	_ = json.Unmarshal(r.m.get("params"), &p)
	row := askRow{ID: livePrefix + a.Name + ":" + strings.Trim(k, `"`), Session: r.sid,
		Live: &liveRow{Method: method, Params: r.m.get("params")}}
	switch method {
	case methodPermission:
		row.Kind, row.Question = proto.AskApprove, p.ToolCall.Title
		if row.Question == "" {
			row.Question = "The agent asks"
		}
		for _, o := range p.Options {
			row.Options = append(row.Options, askOptionRow{Label: o.Name, Detail: o.Kind})
		}
	case methodElicit:
		row.Kind, row.Question = proto.AskClarify, p.Message
		if row.Question == "" {
			row.Question = "The agent asks"
		}
		row.Brief, row.Owner = elicitBrief(r.m.get("params"))
	default:
		return askRow{}, false
	}
	cwd := ""
	if ses := a.sessions[r.sid]; ses != nil {
		cwd = ses.cwd
	}
	row.planSession = planSession{Agent: a.Name, SessionID: r.sid, Cwd: cwd}
	if !r.at.IsZero() {
		row.At = r.at.UTC().Format(time.RFC3339)
	}
	return row, true
}

// answerLive answers live ask b.ID as a desk would: the first answer is
// the request's, and every desk that has it has it withdrawn. ErrNoAsk:
// it was answered already, or withdrawn.
func (s *Server) answerLive(b liveAnswer) (string, error) {
	name, key, ok := strings.Cut(strings.TrimPrefix(b.ID, livePrefix), ":")
	a := s.agent(name)
	if !ok || a == nil {
		return "", plansvc.ErrNoAsk
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	id := rawString(key)
	r := a.in[idKey(id)]
	if r == nil {
		return "", plansvc.ErrNoAsk
	}
	res, said, err := liveResult(r, b)
	if err != nil {
		return "", err
	}
	a.fromDesk(nil, msg{f: fields{"jsonrpc": json.RawMessage(`"2.0"`), "id": id, "result": res}})
	return said, nil
}

// liveResult is the result an answer gives request r, and what it said.
func liveResult(r *inReq, b liveAnswer) (json.RawMessage, string, error) {
	reject := b.Reject || b.Approve != nil && !*b.Approve
	switch r.m.method() {
	case methodPermission:
		if len(b.Result) > 0 && !reject {
			return b.Result, "answered", nil
		}
		var p struct {
			Options []struct {
				OptionID string `json:"optionId"`
				Name     string `json:"name"`
				Kind     string `json:"kind"`
			} `json:"options"`
		}
		_ = json.Unmarshal(r.m.get("params"), &p)
		want := "allow_once"
		if reject {
			want = "reject_once"
		} else if b.Approve == nil {
			return nil, "", errors.New("allow, or reject (a reason is optional)")
		}
		for _, pass := range []func(k string) bool{
			func(k string) bool { return k == want },
			func(k string) bool { return strings.HasPrefix(k, strings.SplitN(want, "_", 2)[0]) },
		} {
			for _, o := range p.Options {
				if pass(o.Kind) {
					res, _ := json.Marshal(map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": o.OptionID}})
					return res, "you chose " + o.Name, nil
				}
			}
		}
		if reject {
			return json.RawMessage(`{"outcome":{"outcome":"cancelled"}}`), "you rejected it", nil
		}
		return nil, "", errors.New("this permission offers no allow")
	case methodElicit:
		if reject {
			return json.RawMessage(`{"action":"decline"}`), "you declined the form", nil
		}
		if len(b.Result) == 0 {
			return nil, "", errors.New("a form is answered with its fields (result), or declined")
		}
		return b.Result, "you answered the form", nil
	}
	return nil, "", errors.New("not an ask")
}

// elicitBrief is a form's briefing and owner, from its _meta.dun (dun's
// questions: internal/acp elicit.go askMeta), and the question's own words
// in place of the message's additions.
func elicitBrief(params json.RawMessage) (*proto.Brief, *ownerRow) {
	var p struct {
		Meta struct {
			Dun struct {
				Brief *proto.Brief    `json:"brief"`
				Owner *proto.AskOwner `json:"owner"`
			} `json:"dun"`
		} `json:"_meta"`
		RequestedSchema struct {
			Meta struct {
				Dun struct {
					Brief *proto.Brief    `json:"brief"`
					Owner *proto.AskOwner `json:"owner"`
				} `json:"dun"`
			} `json:"_meta"`
		} `json:"requestedSchema"`
	}
	if json.Unmarshal(params, &p) != nil {
		return nil, nil
	}
	d := p.Meta.Dun
	if d.Brief == nil && d.Owner == nil {
		d = p.RequestedSchema.Meta.Dun
	}
	return d.Brief, ownerRowOf(d.Owner)
}
