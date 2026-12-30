package acpgw

// Plans and asks in the desk (docs/dun-acp.md "Plans and asks in the
// desk"; docs/sessions.md "Asks on plan steps"; docs/decisions.md "One
// ask"). Two hosts keep plans and asks: dund, for dun's sessions, which
// the gateway asks on its socket (plan_list, plan_answer), as it asks for
// the Scheduled section (sidebar.go dundSched); and the gateway itself,
// for its ACP agents' sessions and task owners (tasks.go). Beside them are
// the live asks (liveasks.go): an agent's request held open now on a
// session (a permission, a form). /plans lists all three, merged, each
// session once; an answer goes to whoever holds the ask (the gateway's
// ids start "pag", a live one's "live:"), the one answer path every
// surface takes. Each session is named the way the desk opens it: the
// gateway's own (agent, sessionId) for a dun session it holds, else
// dund's id on the host's dun agent (a session/load attaches to it).
//
//	GET  /plans                    {host, dund, plans, asks, closed, decisions, askSteps}: closed, the proposals withdrawn or dropped (status), shown on their step; decisions, the calls made for the person (F13)
//	POST /plans/answer             {id, choice?, pick?, approve?, reject?, ask?, note?, result?} → {sent}; 404 when the ask is gone
//	POST /plans/withdraw           {id, reason} → {sent}: the person takes back a pending proposal; 404 when it is gone
//	GET  /plans/image?ask=ID&n=I   a choose ask's image I, from its session's folder or plan dir only

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// decisionRow is a decision made for the person (proto.Decision), with
// its session as the desk opens it and who spawned that session (its root).
type decisionRow struct {
	proto.Decision
	planSession
	SpawnedBy string `json:"spawnedBy,omitempty"`
}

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
	// Summary and Check are its report's line and done when's last check
	// (proto.OpenPlanStep), never the report's text.
	Summary string           `json:"summary,omitempty"`
	Check   *proto.StepCheck `json:"check,omitempty"`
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
	// Finished: every step closed (the listing's finished, served apart).
	Finished bool `json:"finished,omitempty"`
}

// trackedRow is a tracked step as the desk reads it (proto.TrackedStep):
// worker is a plan row's session (dund's id, or the gateway's), and
// workerSession that session as the desk opens it; child the engine child
// in it that works the step ("child 2"); parent "<session>#<step>" of the
// tracked step it nests under ("" the top of its session's tree). Was,
// watch and retargeted are proto.TrackedStep's: the title the delegating
// plan still has when its owner renamed its root, the watch now, and the
// watch's latest change of command.
type trackedRow struct {
	Step          string          `json:"step"`
	Title         string          `json:"title"`
	Was           string          `json:"was,omitempty"`
	Status        string          `json:"status"`
	Move          string          `json:"move,omitempty"`
	Worker        string          `json:"worker,omitempty"`
	WorkerSession *planSession    `json:"workerSession,omitempty"`
	Parent        string          `json:"parent,omitempty"`
	Watch         string          `json:"watch,omitempty"`
	Retargeted    *proto.Retarget `json:"retargeted,omitempty"`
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
	// Why is the owner's reasoning, for the full view.
	Why string `json:"why,omitempty"`
	// Budget: the plan's spend reached its budget and its owner is paused
	// (dund's own ask): the desk's notifications call it a budget pause.
	Budget bool `json:"budget,omitempty"`
	// Artifacts and Use are a proposal's (plansvc propose.go): what it
	// asks to approve, and what will be done with it. Decides, DecidesWhy
	// and InReplyTo a clarify ask's: whose call it is and why, and the
	// request.
	Artifacts  []artifactRow `json:"artifacts,omitempty"`
	Use        string        `json:"use,omitempty"`
	Decides    string        `json:"decides,omitempty"`
	DecidesWhy string        `json:"decidesWhy,omitempty"`
	InReplyTo  string        `json:"inReplyTo,omitempty"`
	// To, ToName and ToWhy: the session the ask waits on ("" the person),
	// its name, and how it came there (owner first: proto.StepAsk.To).
	To     string `json:"to,omitempty"`
	ToName string `json:"toName,omitempty"`
	ToWhy  string `json:"toWhy,omitempty"`
	// Version and Edits are a proposal's (plansvc revise.go): the version
	// shown, which an approval names, and its revisions, in order.
	Version int                  `json:"version,omitempty"`
	Edits   []proto.ProposalEdit `json:"edits,omitempty"`
	// Status is a closed ask's (the listing's closed): a proposal
	// withdrawn or dropped, a question decided (for the person, by its
	// asker: Account is the decision).
	Status  string `json:"status,omitempty"`
	Account string `json:"account,omitempty"`
	// Answer and Outcome are a closed ask's: its answer as recorded, and
	// its step now (docs/asks.md "Closed asks").
	Answer  *proto.AskAnswer  `json:"answer,omitempty"`
	Outcome *proto.AskOutcome `json:"outcome,omitempty"`
	// Trimmed: GET /plans left the closed ask's docText out; GET
	// /plans/ask?id= has it.
	Trimmed bool `json:"trimmed,omitempty"`
	// Live is a live ask's request (liveasks.go): an agent's
	// session/request_permission or elicitation/create, held open now.
	Live *liveRow `json:"live,omitempty"`
	// Brief is the owner's briefing and Owner who owns the ask
	// (docs/asks.md): the desk's queue shows the briefing on top of the
	// owner's chat.
	Brief *proto.Brief `json:"brief,omitempty"`
	Owner *ownerRow    `json:"owner,omitempty"`
	// The queue's (askqueue.go): the plan it belongs to (its ask step's,
	// else its session's), how many open steps wait on it there, and
	// stale: the plan or step that asked is no longer open.
	Plan   string `json:"plan,omitempty"`
	Blocks int    `json:"blocks,omitempty"`
	Stale  bool   `json:"stale,omitempty"`
	// Review: a session review's proposal (reviewprops.go): its kind, the
	// reviewed session's name and its items, approved by number.
	Review *reviewAsk `json:"review,omitempty"`
}

// ownerRow is who owns an ask (proto.AskOwner), as the desk reads it.
type ownerRow struct {
	Session    string `json:"session,omitempty"`
	Plan       string `json:"plan,omitempty"`
	Step       string `json:"step,omitempty"`
	Parent     string `json:"parent,omitempty"`
	ParentStep string `json:"parentStep,omitempty"`
}

func ownerRowOf(o *proto.AskOwner) *ownerRow {
	if o == nil {
		return nil
	}
	return &ownerRow{Session: o.Session, Plan: o.Plan, Step: o.Step, Parent: o.Parent, ParentStep: o.ParentStep}
}

// artifactRow is one artifact of a proposal, as the desk shows it.
type artifactRow struct {
	Label   string `json:"label"`
	Name    string `json:"name,omitempty"`
	Link    string `json:"link,omitempty"`
	Version string `json:"version,omitempty"`
	Text    string `json:"text,omitempty"`
	Mime    string `json:"mime,omitempty"`
}

// artifactRowOf is artifact i of a proposal as the desk shows it.
func artifactRowOf(i int, x proto.Artifact) artifactRow {
	return artifactRow{Label: x.Label(i), Name: x.Name, Link: x.Link, Version: x.Version, Text: x.Text, Mime: x.Mime}
}

// dundPlansWait is how long a listing waits on dund's plan_list.
var dundPlansWait = 5 * time.Second

// errDundSlow: dund did not answer plan_list within dundPlansWait. GET
// /plans says so (503) rather than list nothing: a listing with dund's
// part missing reads as every ask gone (Carl 2026-12-30: "No record of
// this ask." on a loaded box).
var errDundSlow = fmt.Errorf("dund did not answer within %s", dundPlansWait)

// dundPlans is dund's plan_list; an error when dund is not used, does
// not answer (errDundSlow, past dundPlansWait), or is older than
// plan_list.
func (s *Server) dundPlans(ctx context.Context) (proto.PlanListing, error) {
	sock := s.msg.dund()
	if sock == "" {
		return proto.PlanListing{}, errors.New("no dund")
	}
	ctx, cancel := context.WithTimeout(ctx, dundPlansWait)
	defer cancel()
	ev, err := dundAsk(ctx, sock, &proto.PlanList{})
	if ne, ok := err.(net.Error); (ok && ne.Timeout()) || errors.Is(err, context.DeadlineExceeded) {
		return proto.PlanListing{}, errDundSlow
	}
	if err != nil {
		return proto.PlanListing{}, err
	}
	l, ok := ev.Payload.(*proto.PlanListing)
	if !ok {
		return proto.PlanListing{}, errors.New("not a plan listing")
	}
	return *l, nil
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

// plansReply is GET /plans' answer.
type plansReply struct {
	Host      string        `json:"host"`
	Dund      bool          `json:"dund"`
	Plans     []planRow     `json:"plans"`
	Finished  []planRow     `json:"finished"`
	Asks      []askRow      `json:"asks"`
	Closed    []askRow      `json:"closed"`
	Decisions []decisionRow `json:"decisions"`
	AskSteps  []askStepRow  `json:"askSteps"`
}

// servePlans serves GET /plans. A closed ask comes without its document
// (docText; trimmed set): the closed asks are most of a listing (2000
// at most, each with its document: 4 of 4.4 MB on a busy host), and one
// is read when it is opened, from GET /plans/ask.
func (s *Server) servePlans(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET", http.StatusMethodNotAllowed)
		return
	}
	out, err := s.plansOf(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable) // the desk keeps the listing it has
		return
	}
	for i := range out.Closed {
		if out.Closed[i].DocText != "" {
			out.Closed[i].DocText, out.Closed[i].Trimmed = "", true
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// servePlansAsk serves GET /plans/ask?id=: one ask as GET /plans lists
// it, open or closed, with its document. A window that opens an ask
// reads it here, not the whole listing (404: neither open nor closed).
func (s *Server) servePlansAsk(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	id := r.URL.Query().Get("id")
	if r.Method != http.MethodGet || id == "" {
		http.Error(w, "GET ?id=<ask>", http.StatusBadRequest)
		return
	}
	out, err := s.plansOf(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	for _, a := range append(out.Asks, out.Closed...) {
		if a.ID == id {
			writeJSON(w, http.StatusOK, map[string]any{"ask": a})
			return
		}
	}
	http.Error(w, "no such ask", http.StatusNotFound)
}

// plansOf is the listing GET /plans and GET /plans/ask answer from
// (errDundSlow: dund did not answer in time).
func (s *Server) plansOf(r *http.Request) (plansReply, error) {
	l, err := s.dundPlans(r.Context())
	if errors.Is(err, errDundSlow) {
		return plansReply{}, err
	}
	up := err == nil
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
	rowOfPlan := func(p proto.OpenPlan) planRow {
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
				DoneWhen: st.DoneWhen, Body: st.Body, Files: st.Files, Result: st.Result, Summary: st.Summary, Check: st.Check}
			for _, x := range st.XNeeds {
				sr.XNeeds = append(sr.XNeeds, planXNeedRow{Plan: x.Plan, Step: x.Step, Title: x.Title, StepTitle: x.StepTitle, State: x.State})
			}
			row.Steps = append(row.Steps, sr)
		}
		for _, t := range p.Tracked {
			tr := trackedRow{Step: t.Step, Title: t.Title, Was: t.Was, Status: t.Status, Move: t.Move, Worker: t.Worker, Parent: t.Parent,
				Watch: t.Watch, Retargeted: t.Retargeted}
			if t.Worker != "" {
				w := names[t.Worker]
				o := open(t.Worker, w.Name, w.Workspace)
				tr.WorkerSession = &o
			}
			row.Tracked = append(row.Tracked, tr)
		}
		return row
	}
	for _, p := range all {
		plans = append(plans, rowOfPlan(p))
	}
	// The finished plans (every step closed): apart, so nothing counts
	// them open; the desk shows a finished ask's steps from them.
	finished := []planRow{}
	for _, p := range append(gw.Finished, l.Finished...) {
		k := open(p.Session, p.Name, p.Workspace)
		if seen[p.Session] || seen[k.Agent+"\x00"+k.SessionID] {
			continue
		}
		seen[p.Session], seen[k.Agent+"\x00"+k.SessionID] = true, true
		row := rowOfPlan(p)
		row.Finished = true
		finished = append(finished, row)
	}
	for i := range plans {
		bySession[plans[i].Session] = &plans[i]
	}
	for i := range finished {
		bySession[finished[i].Session] = &finished[i]
	}
	rowOf := func(a proto.StepAsk) askRow {
		row := askRow{ID: a.ID, Session: a.Session, Step: a.Step, StepTitle: a.StepTitle, Goal: a.Goal, Kind: a.Kind,
			Question: a.Question, Recommend: a.Recommend, Doc: a.Doc, DocText: a.DocText, DocFormat: a.DocFormat, Picks: a.Picks, At: a.At,
			Why: a.Why, Budget: a.Budget, Decides: a.Decides, DecidesWhy: a.DecidesWhy, InReplyTo: a.InReplyTo,
			Brief: a.Brief, Owner: ownerRowOf(a.Owner), Version: a.Version, Edits: a.Edits, Status: a.Status, Account: a.Account, Answer: a.Answer, Outcome: a.Outcome,
			To: a.To, ToName: a.ToName, ToWhy: a.ToWhy}
		for _, o := range a.Options {
			row.Options = append(row.Options, askOptionRow{Label: o.Label, Detail: o.Detail})
		}
		if p := bySession[a.Session]; p != nil {
			row.planSession, row.SpawnedBy, row.Origin = p.planSession, p.SpawnedBy, p.Origin
		} else {
			row.planSession = open(a.Session, "", "")
		}
		row.Use = a.Use
		for i, x := range a.Artifacts {
			row.Artifacts = append(row.Artifacts, artifactRowOf(i, x))
		}
		return row
	}
	asks := []askRow{}
	askSeen := map[string]bool{}
	for _, a := range append(gw.Asks, l.Asks...) {
		if askSeen[a.ID] {
			continue
		}
		askSeen[a.ID] = true
		asks = append(asks, rowOf(a))
	}
	// The proposals taken back: on their step, never waiting (proto.PlanListing.Closed).
	closed := []askRow{}
	for _, a := range append(gw.Closed, l.Closed...) {
		if !askSeen[a.ID] {
			askSeen[a.ID] = true
			closed = append(closed, rowOf(a))
		}
	}
	// The calls agents made for the person (proto.PlanListing.Decisions, F13), newest first.
	decisions := []decisionRow{}
	for _, d := range append(gw.Decisions, l.Decisions...) {
		row := decisionRow{Decision: d.Decision}
		if p := bySession[d.Session]; p != nil {
			row.planSession, row.SpawnedBy = p.planSession, p.SpawnedBy
		} else {
			row.planSession = open(d.Session, d.SessionName, d.Workspace) // a session with no plan: named as its host has it
		}
		decisions = append(decisions, row)
	}
	slices.SortStableFunc(decisions, func(a, b decisionRow) int { return strings.Compare(b.At, a.At) })
	asks = append(asks, s.liveAsks()...)
	asks = append(asks, s.reviewAsks()...) // reviewprops.go
	asks, steps := joinAsks(all, asks, open, s.dundStatus(r.Context()))
	if steps == nil {
		steps = []askStepRow{}
	}
	return plansReply{Host: s.Name, Dund: up, Plans: plans, Finished: finished, Asks: asks, Closed: closed, Decisions: decisions, AskSteps: steps}, nil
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
	var b liveAnswer
	if json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&b) != nil {
		b.ID = ""
	}
	sent, e := s.answerPlan(r.Context(), b)
	if e != nil {
		e.write(w)
		return
	}
	writeJSON(w, http.StatusOK, planSent{sent})
}

// planSent is POST /plans/answer's and /plans/withdraw's answer, and
// their mutations': the line the session was sent.
type planSent struct {
	Sent string `json:"sent"`
}

// answerPlan answers ask b.ID: a session review's proposal, an agent's
// live request, or a kept ask (dund's or the gateway's own). POST
// /plans/answer and the mutation answerPlan.
func (s *Server) answerPlan(ctx context.Context, b liveAnswer) (string, *opErr) {
	if b.ID == "" {
		return "", &opErr{http.StatusBadRequest, "{id, choice?, pick?, approve?, reject?, ask?, note?, result?}"}
	}
	if isReviewID(b.ID) { // a session review's proposal (reviewprops.go)
		sent, err := s.answerReview(reviewAnswer{ID: b.ID, Approve: b.Approve, Items: b.Items, Reject: b.Reject, Note: b.Note, Report: b.Report})
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, errNoReview) {
				code = http.StatusNotFound
			}
			return "", &opErr{code, err.Error()}
		}
		return sent, nil
	}
	if isLive(b.ID) { // an agent's request held open (liveasks.go)
		sent, err := s.answerLive(b)
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, plansvc.ErrNoAsk) {
				code = http.StatusNotFound
			}
			return "", &opErr{code, err.Error()}
		}
		return sent, nil
	}
	return s.answerKept(ctx, b.PlanAnswer)
}

// servePlansWithdraw serves POST /plans/withdraw: the person withdraws a
// pending proposal, with a one-line reason (docs/decisions.md "Correcting
// a proposal", Carl 2026-12-22): its host keeps it withdrawn, its owner's
// step is dropped and the owner told.
func (s *Server) servePlansWithdraw(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return
	}
	var b proto.ProposalWithdraw
	if json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&b) != nil {
		b.ID = ""
	}
	sent, e := s.withdrawPlan(r.Context(), b)
	if e != nil {
		e.write(w)
		return
	}
	writeJSON(w, http.StatusOK, planSent{sent})
}

// withdrawPlan withdraws the person's pending proposal b.ID (the
// gateway's own, or dund's). POST /plans/withdraw and the mutation
// withdrawPlan.
func (s *Server) withdrawPlan(ctx context.Context, b proto.ProposalWithdraw) (string, *opErr) {
	if b.ID == "" {
		return "", &opErr{http.StatusBadRequest, "{id, reason}"}
	}
	fail := func(err error) *opErr {
		code := http.StatusBadRequest
		switch {
		case errors.Is(err, plansvc.ErrNoAsk), strings.HasPrefix(err.Error(), "no such ask"):
			code = http.StatusNotFound
		case strings.Contains(err.Error(), "did not reach"), errors.Is(err, context.DeadlineExceeded):
			code = http.StatusBadGateway
		}
		return &opErr{code, err.Error()}
	}
	if s.tasks.hasAsk(b.ID) { // the gateway's own (tasks.go)
		got, err := s.tasks.withdraw(b)
		if err != nil {
			return "", fail(err)
		}
		return got.Sent, nil
	}
	sock := s.msg.dund()
	if sock == "" {
		return "", &opErr{http.StatusServiceUnavailable, "dund is not running on this host"}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	ev, err := dundAsk(ctx, sock, &b)
	if err != nil {
		return "", fail(err)
	}
	sent := ""
	if a, ok := ev.Payload.(*proto.PlanAnswered); ok {
		sent = a.Sent
	}
	return sent, nil
}

// reverseDecision is the person's reversal of a decision made for them
// (F13): the gateway's own, or dund's, which refuses one from inside a
// session or of another principal's tree (DecisionReverseFrom).
func (s *Server) reverseDecision(ctx context.Context, b proto.DecisionReverse) (string, *opErr) {
	if b.ID == "" || strings.TrimSpace(b.Words) == "" {
		return "", &opErr{http.StatusBadRequest, "{id, words}"}
	}
	fail := func(err error) *opErr {
		code := http.StatusBadRequest
		switch {
		case errors.Is(err, plansvc.ErrNoDecision), strings.HasPrefix(err.Error(), plansvc.ErrNoDecision.Error()):
			code = http.StatusNotFound
		case strings.Contains(err.Error(), "did not reach"), errors.Is(err, context.DeadlineExceeded):
			code = http.StatusBadGateway
		}
		return &opErr{code, err.Error()}
	}
	if s.tasks.hasDecision(b.ID) { // the gateway's own (tasks.go)
		got, err := s.tasks.reverse(ctx, b)
		if err != nil {
			return "", fail(err)
		}
		return got.Sent, nil
	}
	sock := s.msg.dund()
	if sock == "" {
		return "", &opErr{http.StatusServiceUnavailable, "dund is not running on this host"}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	ev, err := dundAsk(ctx, sock, &b)
	if err != nil {
		return "", fail(err)
	}
	sent := ""
	if a, ok := ev.Payload.(*proto.PlanAnswered); ok {
		sent = a.Sent
	}
	return sent, nil
}

// answerKept answers a kept ask (dund's or the gateway's own).
func (s *Server) answerKept(ctx context.Context, b proto.PlanAnswer) (string, *opErr) {
	if s.tasks.hasAsk(b.ID) { // the gateway's own (tasks.go)
		got, err := s.tasks.answer(b)
		if err != nil {
			code := http.StatusBadRequest
			switch {
			case errors.Is(err, plansvc.ErrNoAsk):
				code = http.StatusNotFound
			case strings.Contains(err.Error(), "did not reach"):
				code = http.StatusBadGateway
			}
			return "", &opErr{code, err.Error()}
		}
		s.syncProposals() // a proposal answered here is withdrawn from the clients
		return got.Sent, nil
	}
	sock := s.msg.dund()
	if sock == "" {
		return "", &opErr{http.StatusServiceUnavailable, "dund is not running on this host"}
	}
	// The answer may start the session's engine: dund waits for it.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	ev, err := dundAsk(ctx, sock, &b)
	if err != nil {
		code := http.StatusBadRequest
		switch {
		case strings.HasPrefix(err.Error(), "no such ask"):
			code = http.StatusNotFound
		case strings.Contains(err.Error(), "did not reach"), errors.Is(err, context.DeadlineExceeded):
			code = http.StatusBadGateway
		}
		return "", &opErr{code, err.Error()}
	}
	sent := ""
	if a, ok := ev.Payload.(*proto.PlanAnswered); ok {
		sent = a.Sent
	}
	return sent, nil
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
	l, _ := s.dundPlans(r.Context()) // none: the gateway's own asks only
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
