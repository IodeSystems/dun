package acpgw

// A review's discussion (Carl 2026-12-19, on one discussion for every
// item: "Yes. Since a review is basically a proposal"; docs/asks.md "A
// review is a proposal"). A proposal's, an ask node's and one of the
// person's asks' discussion is a lazy sub-agent of the session that owns
// the item (harness discuss.go); a review's is the same machinery, keyed
// by the review's id (harness discussreview.go). The reviewed session is
// closed (archived: opening it would bring it back), and the review's
// engine is gone with its turn, so the discussion's parent is a session
// the gateway holds for the review: its host.
//
//   - The host is started on the person's first message (or Discuss),
//     never before: opening the item looks its discussion up and starts
//     nothing. It is a session of the reviewed agent (else of the
//     gateway's first agent that discusses: a dun) in the reviewed folder,
//     started with the review engine's bounds: no exec, no outbox, the
//     review's sandbox, and its own allow-list holding the tree read only
//     and opening the transcript (reviewrun.go; a dun that does not say
//     the tree is read only is not used). It is never prompted: no model
//     runs for it. Its id is kept on the review (host), so the discussion
//     is found again after a reload, an engine's restart or the gateway's.
//   - The discussion is a session dund spawns, SpawnedBy the host (6e;
//     an older host's sub-agent "<host>.<n>"), the desk's ItemDiscussion
//     as for every item. It keeps the host's bounds (--no-exec, the
//     sandbox by its grant, the host's read-only workspace by its
//     session-scope paths): it reads, says, and changes nothing.
//   - The person's answer on the card (/plans/answer) ends it: closed,
//     with no report (there is no owner: the outcome is on the review).
//
//	POST /reviews/discuss {id, start?}
//	  → {n, started?, agent, parent, sessionId, cwd, name}
//
// n is a dun before 6e's sub-agent (0: none, or a spawned session),
// parent the host, sessionId the discussion's own session ("" none: since
// 6e a session dund spawned, SpawnedBy the host; before, "<parent>.<n>"). start absent is
// true: a desk from before 2026-12-19 sent {id} on Discuss alone, and
// opens sessionId as a chat.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
)

// reviewDiscussion is POST /reviews/discuss's answer.
type reviewDiscussion struct {
	N         int    `json:"n"`
	Started   bool   `json:"started,omitempty"`
	Agent     string `json:"agent,omitempty"`
	Parent    string `json:"parent,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
	Name      string `json:"name,omitempty"`
}

// errNoDiscuss: no agent here discusses (none is a dun with _dun/discuss).
var errNoDiscuss = errors.New("no agent on this host discusses a review: it needs a dun that offers _dun/discuss")

// discussDo is POST /reviews/discuss's answer and the mutation
// discussReview's: review id's discussion, started unless start is false
// (a desk before 2026-12-19 sent {id} on Discuss: no start is true).
func (s *Server) discussDo(ctx context.Context, id string, start *bool) (reviewDiscussion, *opErr) {
	if id == "" {
		return reviewDiscussion{}, &opErr{http.StatusBadRequest, "{id, start?}"}
	}
	d, err := s.discussReview(ctx, id, start == nil || *start)
	if err != nil {
		code := http.StatusBadGateway
		if errors.Is(err, errNoReview) {
			code = http.StatusNotFound
		}
		return reviewDiscussion{}, &opErr{code, err.Error()}
	}
	return d, nil
}

// discussReview is review id's discussion: found, or with start started
// (its host first, when it has none).
func (s *Server) discussReview(ctx context.Context, id string, start bool) (reviewDiscussion, error) {
	h := s.reviews
	p, ok := h.props.get(id)
	if !ok || p.State != propPending {
		return reviewDiscussion{}, errNoReview
	}
	if p.Host == "" && !start {
		return reviewDiscussion{}, nil // nothing runs before the person writes
	}
	if p.Host == "" {
		h.hostMu.Lock()
		defer h.hostMu.Unlock()
		if p, ok = h.props.get(id); !ok || p.State != propPending {
			return reviewDiscussion{}, errNoReview
		}
	}
	a := s.agent(p.HostAgent)
	if p.Host == "" {
		var err error
		if a, err = s.reviewHostAgent(ctx, p.Agent); err != nil {
			return reviewDiscussion{}, err
		}
		sid, err := a.startReviewHost(ctx, p.Cwd, p.Transcript, s.reviewSandboxRef(), titleOfArg("Review: "+p.Title))
		if err != nil {
			return reviewDiscussion{}, err
		}
		if p, err = h.props.update(id, func(q *reviewProposal) error {
			if q.Host == "" {
				q.Host, q.HostAgent = sid, a.Name
			}
			return nil
		}); err != nil {
			return reviewDiscussion{}, err
		}
		a = s.agent(p.HostAgent)
	}
	if a == nil {
		return reviewDiscussion{}, fmt.Errorf("no agent %s", p.HostAgent)
	}
	params := map[string]any{"sessionId": p.Host, "review": p.ID, "start": start}
	if start {
		params["item"] = reviewItemText(p)
	}
	var r struct {
		Agent   int    `json:"agent"`   // a dun before 6e: its sub-agent, session <host>.<n>
		Session string `json:"session"` // 6e: the discussion's own session
		Started bool   `json:"started"`
	}
	res, err := a.callAs(ctx, p.Host, p.Cwd, methodDunDiscuss, params)
	if err != nil {
		return reviewDiscussion{}, err
	}
	_ = json.Unmarshal(res, &r)
	out := reviewDiscussion{N: r.Agent, Started: r.Started, Agent: a.Name, Parent: p.Host, Cwd: p.Cwd,
		Name: titleOfArg("Discuss: " + strings.ToLower(reviewKindName(p.Kind)) + " of " + p.Title)}
	switch {
	case r.Session != "":
		out.SessionID = r.Session
	case r.Agent > 0:
		out.SessionID = fmt.Sprintf("%s.%d", p.Host, r.Agent)
	}
	return out, nil
}

// methodDunDiscuss is dun's _dun/discuss (internal/acp discuss.go).
const methodDunDiscuss = "_dun/discuss"

// endReviewDiscussion dismisses p's discussion: the person decided it.
func (h *reviewHub) endReviewDiscussion(p reviewProposal) {
	if p.Host == "" {
		return
	}
	a := h.s.agent(p.HostAgent)
	if a == nil {
		return
	}
	ctx, cancel := context.WithTimeout(h.ctx, initTimeout+time.Minute)
	defer cancel()
	if _, err := a.callAs(ctx, p.Host, p.Cwd, methodDunDiscuss, map[string]any{"sessionId": p.Host, "review": p.ID, "end": true}); err != nil {
		h.s.Logf("dun-acp: review %s: ending its discussion: %v", p.ID, err)
	}
}

// reviewHostAgent is the agent a review's discussion runs on: the
// reviewed one when it discusses, else the first that does.
func (s *Server) reviewHostAgent(ctx context.Context, reviewed string) (*Agent, error) {
	try := func(a *Agent) bool {
		if a == nil || a.isGone() {
			return false
		}
		w := &msgWaiter{id: "review-" + newConnID(), wake: make(chan struct{}, 1)}
		defer a.detach(w)
		ictx, cancel := context.WithTimeout(ctx, initTimeout+5*time.Second)
		defer cancel()
		res, err := a.initialize(ictx, w, json.RawMessage(`{"protocolVersion":1,"clientCapabilities":{}}`))
		return err == nil && offersDiscuss(res)
	}
	if a := s.agent(reviewed); try(a) {
		return a, nil
	}
	for _, a := range s.agentList() {
		if a.Name != reviewed && try(a) {
			return a, nil
		}
	}
	return nil, errNoDiscuss
}

// offersDiscuss: initialize's answer res offers _dun/discuss.
func offersDiscuss(res json.RawMessage) bool {
	var r struct {
		Caps struct {
			Meta map[string]json.RawMessage `json:"_meta"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(res, &r)
	_, ok := r.Caps.Meta["dun/discuss"]
	return ok
}

// startReviewHost starts the host of a review's discussions in cwd, held
// as the review's engine is (reviewrun.go): no exec, no outbox, the
// review's sandbox; its tree read only and the transcript opened by its
// own /file commands, the first answered "is read only" or the host is
// not used. It is named title and never prompted otherwise.
func (a *Agent) startReviewHost(ctx context.Context, cwd, transcript, sandboxRef, title string) (string, error) {
	w := &msgWaiter{id: "review-" + newConnID(), wake: make(chan struct{}, 1)}
	defer a.detach(w)
	ctx, cancel := context.WithTimeout(ctx, initTimeout+30*time.Second)
	defer cancel()
	if _, err := a.initialize(ctx, w, json.RawMessage(`{"protocolVersion":1,"clientCapabilities":{}}`)); err != nil {
		return "", err
	}
	res, err := a.waitCall(ctx, w, 1, "session/new", map[string]any{"cwd": cwd, "mcpServers": []any{},
		"_meta": map[string]any{"dun": map[string]any{"sandbox": sandboxRef, "outbox": false, "exec": false}}}, "")
	if err != nil {
		return "", err
	}
	var nr struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(res, &nr) != nil || nr.SessionID == "" {
		return "", fmt.Errorf("%s answered session/new with no session", a.Name)
	}
	sid := nr.SessionID
	_ = a.rename(sid, title)
	a.mu.Lock()
	if ss := a.sessions[sid]; ss != nil {
		ss.nudged = true
	}
	a.mu.Unlock()
	n := 1 // session/new's id
	say := func(ctx context.Context, line string) (string, error) {
		var said strings.Builder
		n++
		if _, err := a.waitCall(ctx, w, n, "session/prompt", map[string]any{"sessionId": sid, "prompt": []json.RawMessage{textBlock(line)}}, sid, &said); err != nil {
			return "", err
		}
		for said.Len() == 0 { // the reply after the prompt's answer (reviewEngine.say)
			m, ok := w.next(ctx)
			if !ok {
				return "", fmt.Errorf("no reply from %s in time", a.Name)
			}
			if m.method() == "session/update" && m.sessionID() == sid {
				said.WriteString(agentText(m))
			}
		}
		return said.String(), nil
	}
	if err := holdReadOnly(ctx, transcript, say); err != nil {
		return "", err
	}
	return sid, nil
}

// waitCall sends w's request id and waits for its answer; the agent's
// text on session sid meanwhile goes to said (when given).
func (a *Agent) waitCall(ctx context.Context, w *msgWaiter, id int, method string, params any, sid string, said ...*strings.Builder) (json.RawMessage, error) {
	a.mu.Lock()
	a.fromClientLocked(w, request(id, method, params))
	a.mu.Unlock()
	want := fmt.Sprint(id)
	for {
		m, ok := w.next(ctx)
		if !ok {
			return nil, fmt.Errorf("%s: no answer from %s in time", method, a.Name)
		}
		if len(said) > 0 && m.method() == "session/update" && m.sessionID() == sid {
			said[0].WriteString(agentText(m))
			continue
		}
		if !m.isResponse() || string(m.get("id")) != want {
			continue
		}
		if e, failed := m.lookup("error"); failed && string(e) != "null" {
			var x struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(e, &x)
			return nil, fmt.Errorf("%s: %s", method, cmpOr(x.Message, string(e)))
		}
		return m.get("result"), nil
	}
}

// agentText is an agent_message_chunk's text, "" another update.
func agentText(m msg) string {
	var p struct {
		Update struct {
			Kind    string `json:"sessionUpdate"`
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	if json.Unmarshal(m.get("params"), &p) == nil && p.Update.Kind == "agent_message_chunk" && p.Update.Content.Type == "text" {
		return p.Update.Content.Text
	}
	return ""
}

// callAs sends request method to session sid as a client of the
// gateway's own, and is its answer; a session the gateway does not hold
// now (it restarted) is loaded first, as a desk's open does.
func (a *Agent) callAs(ctx context.Context, sid, cwd, method string, params any) (json.RawMessage, error) {
	w := &msgWaiter{id: "review-" + newConnID(), wake: make(chan struct{}, 1)}
	defer a.detach(w)
	ctx, cancel := context.WithTimeout(ctx, initTimeout+time.Minute)
	defer cancel()
	if _, err := a.initialize(ctx, w, json.RawMessage(`{"protocolVersion":1,"clientCapabilities":{}}`)); err != nil {
		return nil, err
	}
	a.mu.Lock()
	held := a.sessions[sid] != nil
	a.mu.Unlock()
	if !held {
		a.fromClient(w, request(1, "session/load", map[string]any{"sessionId": sid, "cwd": cwd, "mcpServers": []any{}}))
		for loaded := false; !loaded; {
			m, ok := w.next(ctx)
			if !ok {
				return nil, fmt.Errorf("%s did not load session %s in time", a.Name, sid)
			}
			if m.isResponse() && string(m.get("id")) == "1" {
				if e, failed := m.lookup("error"); failed && string(e) != "null" {
					return nil, fmt.Errorf("session/load %s: %s", sid, e)
				}
				loaded = true
			}
		}
	}
	return a.waitCall(ctx, w, 2, method, params, "")
}

// reviewItemText is review p as its discussion is briefed with it: what
// it reviews, its summary, its items, what approving does, its transcript.
func reviewItemText(p reviewProposal) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The %s of the closed session %q (in %s), proposed %s.\n", strings.ToLower(reviewKindName(p.Kind)), p.Title, p.Cwd, p.At.UTC().Format("2006-01-02"))
	if p.TaskKind != "" {
		fmt.Fprintf(&b, "Its task kind: %s.\n", p.TaskKind)
	}
	if p.Summary != "" {
		fmt.Fprintf(&b, "Its summary: %s\n", p.Summary)
	}
	b.WriteString("\nIts items:\n\n")
	for _, it := range p.Items {
		fmt.Fprintf(&b, "%d. %s\n", it.N, it.Title)
		if p.Kind == reviewHarness {
			b.WriteString(itemCostLine(it) + "\n")
		}
		if it.Body != "" {
			b.WriteString(it.Body + "\n")
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "Approved, its items are %s.\n", reviewUse(p))
	if p.Transcript != "" {
		fmt.Fprintf(&b, "The closed session's transcript: %s\n", p.Transcript)
	}
	return strings.TrimSpace(b.String())
}

// reviewResolution is the person's decision on p as the one shape of a
// resolution (plansvc.Resolution): recorded on the review, as there is no
// owner to tell (its session is closed).
func reviewResolution(p reviewProposal, said string) string {
	r := plansvc.Resolution{Item: "the " + strings.ToLower(reviewKindName(p.Kind)) + " of " + quoteTitle(p.Title)}
	if note := strings.TrimSpace(p.Note); p.State == propRejected {
		r.Event = "rejected"
		r.What = []string{"Nothing of it is submitted."}
		if note != "" {
			r.Said = []string{note}
		}
	} else {
		r.Event = "approved"
		var ns []string
		for _, it := range p.Items {
			if it.Approved {
				ns = append(ns, fmt.Sprint(it.N))
			}
		}
		r.What = []string{fmt.Sprintf("Items %s of %d, %s.", strings.Join(ns, ", "), len(p.Items), said)}
	}
	return r.Notice().Text()
}

// quoteTitle is a session's name as a resolution quotes it.
func quoteTitle(t string) string { return "“" + t + "”" }
