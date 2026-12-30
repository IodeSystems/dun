package plansvc

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/proto"
)

// Model approvals (docs/dun-acp.md "Model approvals (as built)"): a
// spawn's move to a costlier or unknown-price model, or one without ZDR,
// is an ask of the host's (proto.AskModel), kept in Asks, and the
// person's answers to it are ModelGrants, kept in the host's state. The
// engine asks the host on each such spawn (peer op move_ask) and keeps no
// answer of its own.

// ModelGrantsState is the grants' file's name in State.
const ModelGrantsState = "model-grants.json"

// MoveFingerprint is a move's identity: the session, the asker (a step's
// id, or a hash of the brief), the from and to models.
func MoveFingerprint(session, asker, from, to string) string {
	h := sha256.Sum256([]byte(session + "\x00" + asker + "\x00" + from + "\x00" + to))
	return hex.EncodeToString(h[:12])
}

// ModelGrant is the person's answer to a model ask: Choice a proto.Model*
// option. Allow for this session covers the move Session From→To for any
// asker; Allow once and Deny cover the one Fingerprint. Told: the engine
// read the answer (the model-answer control); one not told is sent again
// when the session's engine next starts.
type ModelGrant struct {
	Fingerprint string `json:"fingerprint"`
	Session     string `json:"session"`
	Asker       string `json:"asker"`
	From        string `json:"from"`
	To          string `json:"to"`
	Choice      string `json:"choice"`
	Note        string `json:"note,omitempty"`
	Ask         string `json:"ask"`
	At          string `json:"at"`
	Told        bool   `json:"told,omitempty"`
	// Quiet: the person pressed Stop after the spawn asked (the ask's
	// Move.Stopped): its answer starts no turn.
	Quiet bool `json:"quiet,omitempty"`
}

// Answer is g as the model-answer control says it.
func (g ModelGrant) Answer() proto.ModelAnswer {
	return proto.ModelAnswer{Ask: g.Ask, Asker: g.Asker, From: g.From, To: g.To, Choice: g.Choice, Note: g.Note, Quiet: g.Quiet}
}

// ModelGrants are the person's answers to model asks, and the one lock a
// move's check and its ask's put are made under.
type ModelGrants struct {
	st     State
	asks   *Asks
	mu     sync.Mutex
	grants []ModelGrant
}

type modelGrantsFile struct {
	Grants []ModelGrant `json:"grants"`
}

// OpenModelGrants reads the grants kept in st; asks is where their asks
// are kept. A file that does not read starts empty (kept as .bad): the
// next spawn asks again.
func OpenModelGrants(st State, asks *Asks) *ModelGrants {
	g := &ModelGrants{st: st, asks: asks}
	b, err := st.ReadState(ModelGrantsState)
	if err != nil || len(b) == 0 {
		return g
	}
	var f modelGrantsFile
	if err := json.Unmarshal(b, &f); err != nil {
		log.Printf("tasks: model grants: %s: %v (kept as %s.bad)", ModelGrantsState, err, ModelGrantsState)
		_ = st.WriteState(ModelGrantsState+".bad", b)
		_ = st.WriteState(ModelGrantsState, nil)
		return g
	}
	g.grants = f.Grants
	return g
}

func (g *ModelGrants) saveLocked() {
	b, err := json.MarshalIndent(modelGrantsFile{Grants: g.grants}, "", "  ")
	if err == nil {
		err = g.st.WriteState(ModelGrantsState, b)
	}
	if err != nil {
		log.Printf("tasks: model grants: %v", err)
	}
}

// ModelVerdict is Check's answer: Verdict a proto.Model* verdict; Ask
// the open ask (ModelWait); New, Check put it; Note the person's words
// with a deny.
type ModelVerdict struct {
	Verdict, Ask, Note string
	New                bool
}

// Check is a spawn's move m in session (owner's), in one step under the
// grants' lock: allowed for the session (session, from, to); denied for
// its fingerprint; allowed once for its fingerprint (the grant is spent
// now); else the open ask for its fingerprint, or a new one. Two spawns of
// one move at once get one ask.
func (g *ModelGrants) Check(owner, session string, m proto.ModelMove, at time.Time) ModelVerdict {
	fp := MoveFingerprint(session, m.Asker, m.From, m.To)
	g.mu.Lock()
	defer g.mu.Unlock()
	if slices.ContainsFunc(g.grants, func(x ModelGrant) bool {
		return x.Choice == proto.ModelAllowSession && x.Session == session && x.From == m.From && x.To == m.To
	}) {
		return ModelVerdict{Verdict: proto.ModelAllow}
	}
	if i := slices.IndexFunc(g.grants, func(x ModelGrant) bool { return x.Fingerprint == fp && x.Choice == proto.ModelDeny }); i >= 0 {
		return ModelVerdict{Verdict: proto.ModelRefused, Ask: g.grants[i].Ask, Note: g.grants[i].Note}
	}
	if i := slices.IndexFunc(g.grants, func(x ModelGrant) bool { return x.Fingerprint == fp && x.Choice == proto.ModelAllowOnce }); i >= 0 {
		g.grants = slices.Delete(g.grants, i, i+1)
		g.saveLocked()
		return ModelVerdict{Verdict: proto.ModelAllow}
	}
	if r, ok := g.asks.OpenMove(session, fp); ok {
		return ModelVerdict{Verdict: proto.ModelWait, Ask: r.ID}
	}
	ask := g.asks.Put(owner, ModelAsk(session, fp, m, at))
	return ModelVerdict{Verdict: proto.ModelWait, Ask: ask.ID, New: true}
}

// ModelAsk is the ask for move m in session, fingerprint fp.
// Its options say what each grants (Allow once, Allow <to> instead of
// <from> this session, Deny for this session), in modelChoices' order.
func ModelAsk(session, fp string, m proto.ModelMove, at time.Time) proto.StepAsk {
	mv := proto.ModelMove{Fingerprint: fp, Asker: m.Asker, From: m.From, To: m.To}
	to, from := nameOr(m.ToName, m.To), nameOr(m.FromName, m.From)
	return proto.StepAsk{Session: session, Kind: proto.AskModel, Move: &mv, At: at.UTC().Format(time.RFC3339),
		StepTitle: "a sub-agent on " + to, Question: m.Question, Why: m.Why, Recommend: proto.ModelAllowOnce,
		Options: []proto.StepAskOption{
			{Label: proto.ModelAllowOnce, Detail: "this sub-agent on " + to + ", this once"},
			{Label: "Allow " + to + " instead of " + from + ", this session", Detail: "every sub-agent this session that moves from " + from + " to " + to},
			{Label: proto.ModelDeny + " for this session", Detail: "this sub-agent is not started on " + to + ", and its retries are refused, this session"},
		}}
}

func nameOr(name, ref string) string {
	if name != "" {
		return name
	}
	return strings.TrimPrefix(ref, "/")
}

// modelChoices are a model ask's choices, in its options' order.
var modelChoices = [...]string{proto.ModelAllowOnce, proto.ModelAllowSession, proto.ModelDeny}

// ModelChoice is the person's choice on model ask r as a proto.Model*
// choice: one of r's option labels, or the choice's own name (an ask kept
// before its options said what they grant).
func ModelChoice(r proto.StepAsk, choice string) (string, error) {
	for i, o := range r.Options {
		if i < len(modelChoices) && o.Label == choice {
			return modelChoices[i], nil
		}
	}
	for _, c := range modelChoices {
		if c == choice {
			return c, nil
		}
	}
	labels := make([]string, 0, len(r.Options))
	for _, o := range r.Options {
		labels = append(labels, strconv.Quote(o.Label))
	}
	return "", fmt.Errorf("pick one: %s", strings.Join(labels, ", "))
}

// Answer takes model ask r out of the open asks and keeps the person's
// choice and note as a grant, not yet told (MarkTold). An ask answered
// already is ErrNoAsk.
func (g *ModelGrants) Answer(r Rec, choice, note string, at time.Time) (ModelGrant, error) {
	choice, err := ModelChoice(r.StepAsk, choice)
	if err != nil {
		return ModelGrant{}, err
	}
	if _, ok := moveOf(r); !ok {
		return ModelGrant{}, fmt.Errorf("ask:%s is no model ask", r.ID)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	taken, ok := g.asks.Take(r.Owner, r.ID)
	if !ok {
		return ModelGrant{}, ErrNoAsk
	}
	m, _ := moveOf(taken) // as kept now: a Stop since r was read
	gr := ModelGrant{Fingerprint: m.Fingerprint, Session: r.Session, Asker: m.Asker, From: m.From, To: m.To,
		Choice: choice, Note: note, Ask: r.ID, At: at.UTC().Format(time.RFC3339), Quiet: m.Stopped}
	g.grants = append(g.grants, gr)
	g.saveLocked()
	return gr, nil
}

// Stopped marks session's open model asks: the person pressed Stop, so
// each one's answer starts no turn. Kept with the ask, past a restart of
// the engine or the host.
func (g *ModelGrants) Stopped(session string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, r := range g.asks.All() {
		if r.Session != session || r.Kind != proto.AskModel || r.Move == nil || r.Move.Stopped {
			continue
		}
		g.asks.Update(r.ID, func(x *Rec) {
			mv := *x.Move
			mv.Stopped = true
			x.Move = &mv
		})
	}
}

// MarkTold records that the engine read the answer to ask id.
func (g *ModelGrants) MarkTold(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for i := range g.grants {
		if g.grants[i].Ask == id && !g.grants[i].Told {
			g.grants[i].Told = true
			g.saveLocked()
		}
	}
}

// Untold is session's answers its engine has not read.
func (g *ModelGrants) Untold(session string) []ModelGrant {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []ModelGrant
	for _, x := range g.grants {
		if x.Session == session && !x.Told {
			out = append(out, x)
		}
	}
	return out
}

// DropSession removes a forgotten session's grants.
func (g *ModelGrants) DropSession(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := len(g.grants)
	if g.grants = slices.DeleteFunc(g.grants, func(x ModelGrant) bool { return x.Session == id }); len(g.grants) != n {
		g.saveLocked()
	}
}

// moveOf is model ask r's move, as kept on it.
func moveOf(r Rec) (proto.ModelMove, bool) {
	if r.Kind != proto.AskModel || r.Move == nil || r.Move.Fingerprint == "" {
		return proto.ModelMove{}, false
	}
	return *r.Move, true
}
