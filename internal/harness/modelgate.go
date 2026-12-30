package harness

import (
	"context"
	"errors"
	"sync"

	"github.com/iodesystems/dun/internal/modelperm"
)

// Model approvals (aw4 i_1m9yg0fd4fr56dbt93de4x, i_1m9yvy1fv077jsw1be6daj;
// docs/dun-acp.md "Model approvals (as built)"). Carl 2026-12-15: "model
// cost increase should be approved, model lateral and downgrade is fine",
// and "If a model, a sub-agent spawn or a fallback would move to a non-ZDR
// model, the person is asked the same way … without the click it's
// refused."
//
// Work dun moves to a model the person did not pick is checked here: a
// sub-agent (its --model, its tier, a step's effort, the child default a
// tier fell to) and a side call's retry on the session's model after its
// tier failed (tierRetry). Same price or cheaper, on a model that honours
// zero retention: it goes, nothing said. Costlier (dun's price table;
// unknown counts as higher), or a model whose provider cannot honour ZDR:
// the person is asked, once for both (modelperm's question: Allow once,
// Allow for this session, Deny). A spawn's question is dund's ask
// (modelask.go): the spawn returns at once, and the answer arrives as a
// control. A side call, or a spawn with no dund that keeps the ask (an
// older dund, or none), waits on the answer in its call. A no, or nobody
// to ask (no Ask: headless; a round dun added), is a refusal the model
// reads, in words that say what to do instead. The person's own pick
// (/model, the composer's model) is not a move: it never comes here.

// moveApprovals are the person's answers the engine asked itself that
// last the session: "for this session" yeses, and a no (a side call's,
// which cannot choose another model; a spawn's, so a retry asks nothing
// again). dund's asks' answers are dund's (modelask.go): asked and told
// are only the moves waiting on them, for the words the model is told.
type moveApprovals struct {
	mu     sync.Mutex
	allow  map[string]bool // moveKey → yes
	denied map[string]bool // moveKey → no
	// asked are the spawns' moves waiting on dund's asks, by ask id; told
	// the asks whose answer the model was told.
	asked map[string]*askedMove
	told  map[string]bool
}

// askedMove is a spawn's move waiting on dund's ask: stopped, the person
// stopped the session since, so the answer starts no turn.
type askedMove struct {
	m       modelperm.Move
	stopped bool
}

func (a *moveApprovals) init() {
	if a.allow == nil {
		a.allow, a.denied = map[string]bool{}, map[string]bool{}
		a.asked, a.told = map[string]*askedMove{}, map[string]bool{}
	}
}

// waiting records move m as waiting on dund's ask id.
func (a *moveApprovals) waiting(id string, m modelperm.Move) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.init()
	if a.asked[id] == nil {
		a.asked[id] = &askedMove{m: m}
	}
}

// answered takes ask id's move: its words (zero: not asked by this
// engine), whether the person stopped since, and whether this is the
// first answer told.
func (a *moveApprovals) answered(id string) (m modelperm.Move, stopped, first bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.init()
	if a.told[id] {
		return modelperm.Move{}, false, false
	}
	a.told[id] = true
	if q := a.asked[id]; q != nil {
		m, stopped = q.m, q.stopped
		delete(a.asked, id)
	}
	return m, stopped, true
}

// stopAsked marks every move waiting on dund's ask as stopped.
func (a *moveApprovals) stopAsked() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, q := range a.asked {
		q.stopped = true
	}
}

func moveKey(kind, provider, model string) string { return kind + "\x00" + provider + "\x00" + model }

// has reports whether k is in the map of a that pick names (read under
// a's lock: init replaces the maps).
func (a *moveApprovals) has(pick func(*moveApprovals) map[string]bool, k string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return pick(a)[k]
}

func allowed(a *moveApprovals) map[string]bool { return a.allow }
func refused(a *moveApprovals) map[string]bool { return a.denied }

func (a *moveApprovals) set(deny bool, k string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.init()
	if deny {
		a.denied[k] = true
	} else {
		a.allow[k] = true
	}
}

// moveReq is one move to check. provider "" is this session's own; model
// "" the session's model.
type moveReq struct {
	who, what, why  string
	provider, model string
	// noZDR: its client was built without zero retention (the provider
	// cannot honour it); the person must say yes to that too.
	noZDR bool
	// from is the model in use the price is compared with: "" provider and
	// model are this session's.
	fromProvider, fromModel string
	// keepDeny: a no lasts the session (side calls, spawns).
	keepDeny bool
	// spawn: a sub-agent's move; asker is its in the move's fingerprint
	// (BriefAsker, StepAsker). dund keeps its question (modelask.go).
	spawn bool
	asker string
	// instead is what the model is told to do instead; "" a spawn's.
	instead string
}

// errMoveRefused marks a move the person refused or nobody could approve.
var errMoveRefused = errors.New("model move refused")

// moveError is a refused move, in the words the model reads.
type moveError struct{ msg string }

func (e *moveError) Error() string { return e.msg }
func (e *moveError) Unwrap() error { return errMoveRefused }

// sessionModel is this harness's provider and model, named.
func (h *Harness) sessionModel() (string, string) { return h.cfg.Provider, h.cfg.Endpoint.Model }

// named is provider and model with "" read as this session's.
func (h *Harness) named(provider, model string) (string, string) {
	sp, sm := h.sessionModel()
	if provider == "" {
		provider = sp
	}
	if model == "" {
		model = sm
	}
	return provider, model
}

// modelWords is a model in words: "gpt-5 on openai".
func modelWords(provider, model string) string {
	if provider == "" {
		return model
	}
	return model + " on " + provider
}

// unattendedKey marks a spawn's context as a loop's plan firing
// (stepDispatch.unattended): a move it needs is refused, never asked —
// the ask would wait on nobody.
type unattendedKey struct{}

// moveAsker is who can answer a move's question: the root's Ask; nil and
// why when nobody can.
func (h *Harness) moveAsker() (AskFunc, string) {
	r := h
	ask := r.askFunc()
	switch {
	case ask == nil:
		return nil, "this session runs without a person to ask (non-interactive)"
	case r.autoRound():
		return nil, "dun started this round, not the person, so no one may be there to answer"
	}
	return ask, ""
}

// moveAllowedOrAskable says whether a move of kind to provider/model may
// still go: approved for the session, or there is a person to ask.
func (h *Harness) moveAllowedOrAskable(kind, provider, model string) bool {
	p, m := h.named(provider, model)
	if h.moves.has(allowed, moveKey(kind, p, m)) {
		return true
	}
	ask, _ := h.moveAsker()
	return ask != nil
}

// price is provider+model's price, ok false unknown.
func (h *Harness) price(provider, model string) (modelperm.Price, bool) {
	if h.cfg.PriceOf == nil {
		return modelperm.Price{}, false
	}
	if provider == h.cfg.Provider {
		provider = "" // the session's own provider, as PriceOf reads it
	}
	return h.cfg.PriceOf(provider, model)
}

// approveMove checks r: nil when it may go (no increase and ZDR kept, or
// approved), else a moveError the model reads.
func (h *Harness) approveMove(ctx context.Context, r moveReq) error {
	toP, toM := h.named(r.provider, r.model)
	fromP, fromM := h.named(r.fromProvider, r.fromModel)
	m := modelperm.Move{Who: r.who, What: r.what, Why: r.why, To: modelWords(toP, toM), From: modelWords(fromP, fromM),
		NoZDR: r.noZDR, Provider: toP}
	if h.cfg.PriceOf != nil && (toP != fromP || toM != fromM) {
		m.ToPrice, m.ToOK = h.price(toP, toM)
		m.FromPrice, m.FromOK = h.price(fromP, fromM)
		m.Costlier = modelperm.Costlier(m.FromPrice, m.FromOK, m.ToPrice, m.ToOK)
	}
	root := h
	kinds := []string{}
	if m.Costlier {
		kinds = append(kinds, moveKey("cost", toP, toM)+"\x00"+fromP+"\x00"+fromM)
	}
	if m.NoZDR {
		kinds = append(kinds, moveKey("zdr", toP, toM))
	}
	need := kinds[:0:0]
	for _, k := range kinds {
		if root.moves.has(refused, k) {
			return &moveError{msg: refusedWords(m, "the person refused it earlier this session", r.instead)}
		}
		if !root.moves.has(allowed, k) {
			need = append(need, k)
		}
	}
	if len(need) == 0 {
		return nil
	}
	ask, why := h.moveAsker()
	if ctx.Value(unattendedKey{}) != nil {
		ask, why = nil, "a loop's plan firing started this, not the person, so no one may be there to answer"
	}
	if ask == nil {
		return &moveError{msg: refusedWords(m, why+"; it is never allowed without the person", r.instead)}
	}
	if r.spawn {
		// dund keeps the question; an older dund, or none: asked here.
		if link, ok := h.cfg.Peers.(MoveAskLink); ok {
			if err := h.moveAskDund(ctx, link, m, r, modelRef(fromP, fromM), modelRef(toP, toM)); !errors.Is(err, ErrNoMoveAsk) {
				return err
			}
		}
	}
	opts, rec := modelperm.Options()
	ans, err := ask(ctx, m.Question(), opts, false, false, rec)
	if err != nil {
		return &moveError{msg: refusedWords(m, "the person was asked and gave no answer ("+err.Error()+")", r.instead)}
	}
	a, note := modelperm.Parse(ans)
	switch a {
	case modelperm.Session:
		for _, k := range need {
			root.moves.set(false, k)
		}
		return nil
	case modelperm.Once:
		return nil
	}
	if r.keepDeny || r.spawn {
		for _, k := range need {
			root.moves.set(true, k)
		}
	}
	said := "the person said no"
	if note != "" {
		said += ": " + note
	}
	return &moveError{msg: refusedWords(m, said, r.instead)}
}

// refusedWords is a refused move as the model reads it: what, why, and
// what to do instead (instead; "" a spawn's). The reason leads, without
// "it": an unknown price reads "dun cannot show the move costs no more",
// which "it" cannot front.
func refusedWords(m modelperm.Move, why, instead string) string {
	s := m.What + " on " + m.To + " refused: " + m.Reason() + ", and " + why + "."
	if instead != "" {
		return s + " " + instead
	}
	switch {
	case m.Costlier && m.NoZDR:
		s += " Use a model that costs the same or less and keeps zero data retention"
	case m.Costlier:
		s += " Use a model that costs the same or less (" + m.From + ": " + m.FromPrice.Words(m.FromOK) + ")"
	default:
		s += " Use a model that keeps zero data retention"
	}
	return s + ", or leave --model and --tier out to run on this session's own model."
}
