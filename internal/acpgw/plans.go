package acpgw

// Plans and asks in the desk (docs/dun-acp.md "Plans and asks in the
// desk"; docs/sessions.md "Asks on plan steps"). Two hosts keep plans and
// asks: dund, for dun's sessions, which the gateway asks on its socket
// (plan_list, plan_answer), as it asks for the Scheduled section
// (sidebar.go dundSched); and the gateway itself, for its ACP agents'
// sessions and task owners (tasks.go). /plans lists both, merged, each
// session once; an answer goes to the host whose ask it is (the gateway's
// ids start "pag"). Each session is named the way the desk opens it: the
// gateway's own (agent, sessionId) for a dun session it holds, else dund's
// id on the host's dun agent (a session/load attaches to it).
//
//	GET  /plans                    {host, dund, plans, asks}
//	POST /plans/answer             {id, choice?, pick?, approve?, note?} → {sent}; 404 when the ask is gone
//	GET  /plans/image?ask=ID&n=I   a choose ask's image I, from its session's folder or plan dir only
//	POST /plans/revise             {id, text} → {rev}: an outbox text item's words, edited (outbox.go)

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// planSession is a session as the desk opens it.
type planSession struct {
	Agent     string `json:"agent"`
	SessionID string `json:"sessionId"`
	Name      string `json:"name,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
}

type planStepRow struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Status    string   `json:"status"`
	BlockedBy string   `json:"blockedBy,omitempty"`
	ReadyWhen string   `json:"readyWhen,omitempty"`
	Reason    string   `json:"reason,omitempty"`
	Needs     []string `json:"needs,omitempty"`
	Owner     string   `json:"owner,omitempty"`
	Ask       string   `json:"ask,omitempty"`
	DoneWhen  string   `json:"doneWhen,omitempty"`
	Body      string   `json:"body,omitempty"`
	Files     []string `json:"files,omitempty"`
	Result    string   `json:"result,omitempty"`
	// XNeeds are its needs on other plans' steps: the plan (dund's session
	// id, a plan row's session), its step, their titles, and the state.
	XNeeds []planXNeedRow `json:"xneeds,omitempty"`
}

type planXNeedRow struct {
	Plan      string `json:"plan"`
	Step      string `json:"step"`
	Title     string `json:"title,omitempty"`
	StepTitle string `json:"stepTitle,omitempty"`
	State     string `json:"state,omitempty"`
}

type planRow struct {
	Session string `json:"session"`
	planSession
	Goal      string        `json:"goal,omitempty"`
	Closed    int           `json:"closed"`
	Total     int           `json:"total"`
	Asks      int           `json:"asks"`
	SpawnedBy string        `json:"spawnedBy,omitempty"`
	Origin    *planSession  `json:"origin,omitempty"`
	At        string        `json:"at,omitempty"`
	Steps     []planStepRow `json:"steps"`
	// Its owner's run (plansvc, dund's planslots.go): queued for a running
	// slot, paused at its budget ("budget") or stopped there ("stopped"),
	// its spend as the gateway reported it against its budget, and spend
	// unknown (no call reported a cost).
	Queued       bool     `json:"queued,omitempty"`
	Paused       string   `json:"paused,omitempty"`
	Spend        *float64 `json:"spend,omitempty"`
	Budget       float64  `json:"budget,omitempty"`
	SpendUnknown bool     `json:"spendUnknown,omitempty"`
	// WaitingOn: the title of the plan it waits on, a need of an open step
	// on another plan's step not done ("" none).
	WaitingOn string `json:"waitingOn,omitempty"`
	// Tracked: its tracked steps (proto.TrackedStep), nested across the
	// merged plans (plansvc.NestTracked).
	Tracked []trackedRow `json:"tracked,omitempty"`
}

// trackedRow is a tracked step as the desk reads it (proto.TrackedStep):
// worker is a plan row's session (dund's id, or the gateway's), and
// workerSession that session as the desk opens it; child the engine child
// in it that works the step ("child 2"); parent "<session>#<step>" of the
// tracked step it nests under ("" the top of its session's tree).
type trackedRow struct {
	Step          string       `json:"step"`
	Title         string       `json:"title"`
	Status        string       `json:"status"`
	Move          string       `json:"move,omitempty"`
	Worker        string       `json:"worker,omitempty"`
	WorkerSession *planSession `json:"workerSession,omitempty"`
	Child         string       `json:"child,omitempty"`
	Parent        string       `json:"parent,omitempty"`
}

type askOptionRow struct {
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
}

type askRow struct {
	ID      string `json:"id"`
	Session string `json:"session"`
	planSession
	Step      string         `json:"step"`
	StepTitle string         `json:"stepTitle,omitempty"`
	Goal      string         `json:"goal,omitempty"`
	Kind      string         `json:"kind"`
	Question  string         `json:"question"`
	Options   []askOptionRow `json:"options,omitempty"`
	Recommend string         `json:"recommend,omitempty"`
	Doc       string         `json:"doc,omitempty"`
	DocText   string         `json:"docText,omitempty"`
	DocFormat string         `json:"docFormat,omitempty"`
	Picks     []string       `json:"picks,omitempty"`
	At        string         `json:"at,omitempty"`
	SpawnedBy string         `json:"spawnedBy,omitempty"`
	Origin    *planSession   `json:"origin,omitempty"`
	// The full view's (docs/dun-acp.md "An ask in full"): the owner's
	// reasoning, the working copy's revision and the original, the fork.
	Why           string       `json:"why,omitempty"`
	Rev           int          `json:"rev,omitempty"`
	Original      string       `json:"original,omitempty"`
	OriginalPicks []string     `json:"originalPicks,omitempty"`
	Fork          *planSession `json:"fork,omitempty"`
	Work          string       `json:"work,omitempty"`
	// NoFork: the ask has no discussion, and why (an owner that is not
	// dun: its conversation is not dun's to fork).
	NoFork string `json:"noFork,omitempty"`
	// Budget: the plan's spend reached its budget and its owner is paused
	// (dund's own ask): the desk's notifications call it a budget pause.
	Budget bool `json:"budget,omitempty"`
	// Outbox is an outbox ask's item (outbox.go); Decides, DecidesWhy and
	// InReplyTo a clarify ask's: whose call it is and why, and the request.
	Outbox     *outboxRow `json:"outbox,omitempty"`
	Decides    string     `json:"decides,omitempty"`
	DecidesWhy string     `json:"decidesWhy,omitempty"`
	InReplyTo  string     `json:"inReplyTo,omitempty"`
}

// noForkWhy is why a gateway owner's ask has no discussion.
const noForkWhy = "No discussion here: a discussion is a dun session forked from a dun owner's conversation, and this ask's owner is another agent. Answer it, or open its session."

// dundPlans is dund's plan_list; ok false when dund is not used or does
// not answer (or is older than plan_list).
func (s *Server) dundPlans(ctx context.Context) (proto.PlanListing, bool) {
	sock := s.msg.dund()
	if sock == "" {
		return proto.PlanListing{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ev, err := dundAsk(ctx, sock, &proto.PlanList{})
	if err != nil {
		return proto.PlanListing{}, false
	}
	l, ok := ev.Payload.(*proto.PlanListing)
	if !ok {
		return proto.PlanListing{}, false
	}
	return *l, true
}

// planOpener names dund session ids as the desk opens them.
func (s *Server) planOpener(ctx context.Context) func(id, name, cwd string) planSession {
	held := s.dundHeld()
	agent := ""
	if a := s.dunAgent(ctx); a != nil {
		agent = a.Name
	}
	return func(id, name, cwd string) planSession {
		if k, ok := held[id]; ok {
			return planSession{Agent: k[0], SessionID: k[1], Name: name, Cwd: cwd}
		}
		return planSession{Agent: agent, SessionID: id, Name: name, Cwd: cwd}
	}
}

// servePlans serves GET /plans.
func (s *Server) servePlans(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET", http.StatusMethodNotAllowed)
		return
	}
	l, up := s.dundPlans(r.Context())
	dundOpen := s.planOpener(r.Context())
	gw := s.tasks.listing() // tasks.go: the gateway's own
	mine := map[string]bool{}
	for _, p := range gw.Plans {
		mine[p.Session] = true
	}
	for _, a := range gw.Asks {
		mine[a.Session] = true
	}
	open := func(id, name, cwd string) planSession {
		if mine[id] {
			p := s.tasks.opener(id)
			if name != "" {
				p.Name = name
			}
			return p
		}
		return dundOpen(id, name, cwd)
	}
	plans := []planRow{}
	bySession := map[string]*planRow{}
	seen := map[string]bool{}
	var all []proto.OpenPlan
	for _, p := range append(gw.Plans, l.Plans...) {
		k := open(p.Session, p.Name, p.Workspace)
		if seen[p.Session] || seen[k.Agent+"\x00"+k.SessionID] {
			continue // each session once
		}
		seen[p.Session], seen[k.Agent+"\x00"+k.SessionID] = true, true
		all = append(all, p)
	}
	plansvc.NestTracked(all) // a gateway owner's steps under a dund step, and the other way
	names := map[string]proto.OpenPlan{}
	for _, p := range all {
		names[p.Session] = p
	}
	for _, p := range all {
		row := planRow{Session: p.Session, planSession: open(p.Session, p.Name, p.Workspace), Goal: p.Goal, Closed: p.Closed,
			Total: p.Total, Asks: p.Asks, SpawnedBy: p.SpawnedBy, At: p.At, Steps: []planStepRow{},
			Queued: p.Queued, Paused: p.Paused, Spend: p.Spend, Budget: p.Budget, SpendUnknown: p.SpendUnknown, WaitingOn: p.WaitingOn}
		if p.SpawnedBy != "" && p.SpawnedBy != proto.PlanOwnerOf && p.SpawnedByName != "" {
			o := open(p.SpawnedBy, p.SpawnedByName, p.SpawnedByWorkspace)
			row.Origin = &o
		}
		for _, st := range p.Steps {
			sr := planStepRow{ID: st.ID, Title: st.Title, Status: st.Status, BlockedBy: st.BlockedBy,
				ReadyWhen: st.ReadyWhen, Reason: st.Reason, Needs: st.Needs, Owner: st.Owner, Ask: st.Ask,
				DoneWhen: st.DoneWhen, Body: st.Body, Files: st.Files, Result: st.Result}
			for _, x := range st.XNeeds {
				sr.XNeeds = append(sr.XNeeds, planXNeedRow{Plan: x.Plan, Step: x.Step, Title: x.Title, StepTitle: x.StepTitle, State: x.State})
			}
			row.Steps = append(row.Steps, sr)
		}
		for _, t := range p.Tracked {
			tr := trackedRow{Step: t.Step, Title: t.Title, Status: t.Status, Move: t.Move, Worker: t.Worker, Child: t.Child, Parent: t.Parent}
			if t.Worker != "" {
				w := names[t.Worker]
				o := open(t.Worker, w.Name, w.Workspace)
				tr.WorkerSession = &o
			}
			row.Tracked = append(row.Tracked, tr)
		}
		plans = append(plans, row)
	}
	for i := range plans {
		bySession[plans[i].Session] = &plans[i]
	}
	asks := []askRow{}
	askSeen := map[string]bool{}
	for _, a := range append(gw.Asks, l.Asks...) {
		if askSeen[a.ID] {
			continue
		}
		askSeen[a.ID] = true
		row := askRow{ID: a.ID, Session: a.Session, Step: a.Step, StepTitle: a.StepTitle, Goal: a.Goal, Kind: a.Kind,
			Question: a.Question, Recommend: a.Recommend, Doc: a.Doc, DocText: a.DocText, DocFormat: a.DocFormat, Picks: a.Picks, At: a.At,
			Why: a.Why, Rev: a.Rev, Original: a.Original, OriginalPicks: a.OriginalPicks, Work: a.Work, Budget: a.Budget,
			Decides: a.Decides, DecidesWhy: a.DecidesWhy, InReplyTo: a.InReplyTo}
		if a.Fork != "" {
			f := open(a.Fork, "", a.Work)
			row.Fork = &f
		}
		if mine[a.Session] && !a.Budget {
			row.NoFork = noForkWhy
		}
		for _, o := range a.Options {
			row.Options = append(row.Options, askOptionRow{Label: o.Label, Detail: o.Detail})
		}
		if p := bySession[a.Session]; p != nil {
			row.planSession, row.SpawnedBy, row.Origin = p.planSession, p.SpawnedBy, p.Origin
		} else {
			row.planSession = open(a.Session, "", "")
		}
		s.outboxRow(&row, a)
		asks = append(asks, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"host": s.Name, "dund": up, "plans": plans, "asks": asks})
}

// servePlansAnswer serves POST /plans/answer: the person's answer to an
// ask, for dund to deliver.
func (s *Server) servePlansAnswer(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return
	}
	var b proto.PlanAnswer
	if json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&b) != nil || b.ID == "" {
		http.Error(w, "{id, choice?, pick?, approve?, reject?, ask?, note?}", http.StatusBadRequest)
		return
	}
	told, err := s.outboxAnswer(r.Context(), &b) // an outbox approval: recorded here, where the gate is
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	settle := func(ok bool) {
		if told != nil {
			told(ok)
		}
	}
	if s.tasks.hasAsk(b.ID) { // the gateway's own (tasks.go)
		got, err := s.tasks.answer(b)
		settle(err == nil)
		if err != nil {
			code := http.StatusBadRequest
			switch {
			case errors.Is(err, plansvc.ErrNoAsk):
				code = http.StatusNotFound
			case strings.Contains(err.Error(), "did not reach"):
				code = http.StatusBadGateway
			}
			http.Error(w, err.Error(), code)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"sent": got.Sent})
		return
	}
	sock := s.msg.dund()
	if sock == "" {
		settle(false)
		http.Error(w, "dund is not running on this host", http.StatusServiceUnavailable)
		return
	}
	// The answer may start the session's engine: dund waits for it.
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	ev, err := dundAsk(ctx, sock, &b)
	settle(err == nil)
	if err != nil {
		code := http.StatusBadRequest
		switch {
		case strings.HasPrefix(err.Error(), "no such ask"):
			code = http.StatusNotFound
		case strings.Contains(err.Error(), "did not reach"), errors.Is(err, context.DeadlineExceeded):
			code = http.StatusBadGateway
		}
		http.Error(w, err.Error(), code)
		return
	}
	sent := ""
	if a, ok := ev.Payload.(*proto.PlanAnswered); ok {
		sent = a.Sent
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": sent})
}

// servePlansFork serves POST /plans/fork {id}: the ask's discussion, a
// session forked from its owner at the ask (made, or the one it has).
func (s *Server) servePlansFork(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return
	}
	var b proto.PlanFork
	if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b) != nil || b.ID == "" {
		http.Error(w, "{id}", http.StatusBadRequest)
		return
	}
	if s.tasks.hasAsk(b.ID) { // a gateway owner's: no discussion
		http.Error(w, noForkWhy, http.StatusConflict)
		return
	}
	sock := s.msg.dund()
	if sock == "" {
		http.Error(w, "dund is not running on this host", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute) // an engine starts
	defer cancel()
	ev, err := dundAsk(ctx, sock, &b)
	if err != nil {
		code := http.StatusBadGateway
		if strings.HasPrefix(err.Error(), "no such ask") {
			code = http.StatusNotFound
		}
		http.Error(w, err.Error(), code)
		return
	}
	f, ok := ev.Payload.(*proto.PlanForked)
	if !ok {
		http.Error(w, "dund answered without the fork (an older dund?)", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, s.planOpener(r.Context())(f.Session, f.Name, f.Workspace))
}

// servePlansImage serves GET /plans/image?ask=ID&n=I: image I of a choose
// ask, only from under the ask's roots (its session's folder and plan dir,
// as dund knows them), and only an image.
func (s *Server) servePlansImage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	id := r.URL.Query().Get("ask")
	n, err := strconv.Atoi(r.URL.Query().Get("n"))
	if id == "" || err != nil || n < 0 {
		http.Error(w, "?ask=<id>&n=<index>", http.StatusBadRequest)
		return
	}
	l, _ := s.dundPlans(r.Context())
	for _, a := range append(s.tasks.listing().Asks, l.Asks...) {
		if a.ID != id {
			continue
		}
		if n >= len(a.Picks) {
			http.NotFound(w, r)
			return
		}
		real, err := confine(a.Picks[n], a.Roots)
		if err != nil {
			fileError(w, err)
			return
		}
		serveImage(w, real)
		return
	}
	http.Error(w, "no such ask: it was answered or cancelled", http.StatusNotFound)
}
