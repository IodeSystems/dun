package harness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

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
// Allow for this session, Deny). A side call waits on the answer in its
// call. A spawn's question outlives its call (detach): the call waits
// moveWait, then returns "waiting on the person", and the question stays
// open until the person answers, stops, or the session ends; the answer
// is kept for the retry and told to the model. A no, or nobody to ask (no
// Ask: headless; a round dun added), is a refusal the model reads, in
// words that say what to do instead. The person's own pick (/model, the
// composer's model) is not a move: it never comes here.

// moveApprovals are the person's answers that last the session: "for this
// session" yeses, a no (a side call's, which cannot choose another model;
// a spawn's, so a retry asks nothing again), an Allow once that came after
// its call returned (the next retry of that move takes it), and the
// spawn questions open now, by their moves' keys.
type moveApprovals struct {
	mu     sync.Mutex
	allow  map[string]bool // moveKey → yes
	denied map[string]bool // moveKey → no
	once   map[string]bool // the joined keys of one question → a yes for one retry
	open   map[string]*moveQ
	wait   time.Duration // a test's moveWait; 0 moveWait
	// asked are the spawns' moves waiting on dund's asks (modelask.go), by
	// ask id; told the asks whose answer the model was told.
	asked map[string]*askedMove
	told  map[string]bool
}

// askedMove is a spawn's move waiting on dund's ask: stopped, the person
// stopped the session since, so the answer starts no turn.
type askedMove struct {
	m       modelperm.Move
	stopped bool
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

// moveQ is a spawn's question open now: done closes at its answer, and
// stop ends it (the person's Stop, the session's end).
type moveQ struct {
	done chan struct{}
	stop context.CancelCauseFunc
	err  error // the move's verdict: nil allowed, else a moveError
	// gone: the call that asked returned before the answer, so the model
	// is told it (moveTold).
	gone bool
	// words: the move as the model reads it ("a sub-agent on gem"), for
	// MovesFile.
	words string
}

// moveWait is how long a spawn's call waits on the person's answer before
// it returns "waiting on the person": under bash's execGrace (30s), past
// which the call would be a background job and its turn could end.
// moveApprovals.wait over it: a test's.
const moveWait = 20 * time.Second

// moveStopped and moveClosed end a spawn's question: the person's Stop,
// the session's end. A call's end cause (callEnded), so the engine's ask
// closes the question for every client (cmd/dun engineAsk).
var (
	moveStopped = callEnded{reason: "the person stopped"}
	moveClosed  = callEnded{reason: "the session ended"}
)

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

func (a *moveApprovals) init() {
	if a.allow == nil {
		a.allow, a.denied, a.once, a.open = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]*moveQ{}
		a.asked, a.told = map[string]*askedMove{}, map[string]bool{}
	}
}

// takeOnce takes the Allow once kept for question qk.
func (a *moveApprovals) takeOnce(qk string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.once[qk] {
		return false
	}
	delete(a.once, qk)
	return true
}

// isOpen reports whether question qk is open now.
func (a *moveApprovals) isOpen(qk string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.open[qk] != nil
}

// stopAll ends every spawn question open now, with cause.
func (a *moveApprovals) stopAll(cause error) {
	a.mu.Lock()
	qs := make([]*moveQ, 0, len(a.open))
	for _, q := range a.open {
		qs = append(qs, q)
	}
	a.mu.Unlock()
	for _, q := range qs {
		q.stop(cause)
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
	// keepDeny: a no lasts the session (side calls; a detached one's
	// always does).
	keepDeny bool
	// detach: a spawn's. The question outlives the call: past moveWait
	// the call returns "waiting on the person", and the answer is kept.
	detach bool
	// instead is what the model is told to do instead; "" a spawn's.
	instead string
	// asker is a spawn's in its move's fingerprint (BriefAsker, StepAsker).
	asker string
}

// errMoveRefused marks a move the person refused or nobody could approve.
var errMoveRefused = errors.New("model move refused")

// moveError is a refused move, in the words the model reads; cause is
// why the question gave no answer, when it gave none.
type moveError struct {
	msg   string
	cause error
}

func (e *moveError) Error() string { return e.msg }
func (e *moveError) Unwrap() []error {
	if e.cause != nil {
		return []error{errMoveRefused, e.cause}
	}
	return []error{errMoveRefused}
}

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
	// One question per move, for what it is and who asks: an Allow once
	// for a brief's sub-agent is not another brief's.
	qk := r.what + "\x02" + h.SessionID() + "\x02" + strings.Join(need, "\x01")
	if r.detach && root.moves.takeOnce(qk) {
		return nil // the person's Allow once, given after the call that asked returned
	}
	ask, why := h.moveAsker()
	if ctx.Value(unattendedKey{}) != nil {
		ask, why = nil, "a loop's plan firing started this, not the person, so no one may be there to answer"
	}
	if ask != nil && r.detach {
		// dund keeps the question (modelask.go); an older dund, or none:
		// the engine asks, below.
		if link, ok := h.cfg.Peers.(MoveAskLink); ok {
			if err := h.moveAskDund(ctx, link, m, r, modelRef(fromP, fromM), modelRef(toP, toM)); !errors.Is(err, ErrNoMoveAsk) {
				return err
			}
		}
	}
	if ask == nil {
		if r.detach && root.moves.isOpen(qk) {
			return &moveError{msg: pendingWords(m)}
		}
		return &moveError{msg: refusedWords(m, why+"; it is never allowed without the person", r.instead)}
	}
	if !r.detach {
		return h.askMove(ctx, ask, m, r, need)
	}
	return h.askMoveDetached(ctx, ask, m, r, need, qk)
}

// askMove asks the person about m and waits for the answer in ctx: nil
// allowed, else a moveError. need are the moves' keys it decides.
func (h *Harness) askMove(ctx context.Context, ask AskFunc, m modelperm.Move, r moveReq, need []string) error {
	opts, rec := modelperm.Options()
	ans, err := ask(ctx, m.Question(), opts, false, false, rec)
	if err != nil {
		return &moveError{msg: refusedWords(m, "the person was asked and gave no answer ("+err.Error()+")", r.instead), cause: err}
	}
	a, note := modelperm.Parse(ans)
	switch a {
	case modelperm.Session:
		for _, k := range need {
			h.moves.set(false, k)
		}
		return nil
	case modelperm.Once:
		return nil
	}
	if r.keepDeny || r.detach {
		for _, k := range need {
			h.moves.set(true, k)
		}
	}
	said := "the person said no"
	if note != "" {
		said += ": " + note
	}
	return &moveError{msg: refusedWords(m, said, r.instead)}
}

// askMoveDetached asks the person about a spawn's move m as a question
// that outlives the call: open under qk until the person answers, stops,
// or the session ends. The call waits moveWait (or its ctx) for the
// answer; past it, it returns pendingWords and the answer, when it comes,
// is kept (an Allow once for qk's next retry) and told to the model.
func (h *Harness) askMoveDetached(ctx context.Context, ask AskFunc, m modelperm.Move, r moveReq, need []string, qk string) error {
	qctx, stop := context.WithCancelCause(context.WithoutCancel(ctx))
	q := &moveQ{done: make(chan struct{}), stop: stop, words: m.What + " on " + m.To}
	// The check and the insert under one lock: two spawns at once ask once.
	h.moves.mu.Lock()
	h.moves.init()
	if h.moves.open[qk] != nil {
		h.moves.mu.Unlock()
		stop(nil)
		return &moveError{msg: pendingWords(m)} // asked already: no second question
	}
	h.moves.open[qk] = q
	h.moves.mu.Unlock()
	h.movesSave()
	go func() {
		defer stop(nil)
		err := h.askMove(qctx, ask, m, r, need)
		cause := context.Cause(qctx)
		if err != nil && cause != nil {
			c := cause
			var e callEnded
			if errors.As(c, &e) {
				c = errors.New(e.reason)
			}
			err = &moveError{msg: refusedWords(m, "the question closed without an answer: "+c.Error(), r.instead), cause: c}
		}
		// The engine's stop or the session's end: the question is lost,
		// and the record of it stays for the next engine to tell
		// (movesLost).
		lost := errors.Is(err, ErrSuspended) || cause == error(moveClosed)
		h.moves.mu.Lock()
		if h.moves.open[qk] == q {
			delete(h.moves.open, qk)
		}
		q.err = err
		gone := q.gone
		if gone && err == nil {
			h.moves.once[qk] = true // the retry's; a session yes is in allow already
		}
		close(q.done)
		h.moves.mu.Unlock()
		if lost {
			return
		}
		h.movesSave()
		if gone {
			h.moveTold(m, err, cause)
		}
	}()
	wait := moveWait
	if h.moves.wait > 0 {
		wait = h.moves.wait
	}
	t := time.NewTimer(wait) // the call's wait: see moveWait
	defer t.Stop()
	select {
	case <-q.done:
		return q.err
	case <-t.C:
	case <-ctx.Done():
	}
	h.moves.mu.Lock()
	defer h.moves.mu.Unlock()
	select {
	case <-q.done:
		return q.err // answered as the wait ended
	default:
	}
	q.gone = true
	return &moveError{msg: pendingWords(m)}
}

// moveTold tells the model the answer to a spawn's question whose call
// returned before it. The person's answer wakes the session, as the
// person's turn. Their Stop wakes nothing: the note waits for the next
// turn.
func (h *Harness) moveTold(m modelperm.Move, err error, cause error) {
	if err == nil {
		h.tell("The person allowed "+m.What+" on "+m.To+". Run the same dunctl agent run again: it passes without asking.", true, true, "")
		return
	}
	stopped := cause == error(moveStopped)
	h.tell(err.Error(), !stopped, !stopped, "")
}

// MovesFile is the sidecar that lists a session's open model questions
// (modelgate.go): the next engine tells the model each was lost.
func MovesFile(sessionFile string) string {
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".moves.json"
}

// movesSave writes the open model questions' words to MovesFile; none
// open removes it.
func (h *Harness) movesSave() {
	if h.cfg.SessionFile == "" {
		return
	}
	h.moves.mu.Lock()
	defer h.moves.mu.Unlock()
	var words []string
	for _, q := range h.moves.open {
		words = append(words, q.words)
	}
	f := MovesFile(h.cfg.SessionFile)
	if len(words) == 0 {
		_ = os.Remove(f)
		return
	}
	sort.Strings(words)
	b, _ := json.Marshal(words)
	_ = os.WriteFile(f, b, 0o600)
}

// movesLost tells the model, at the engine's start, each model question
// the last engine left open (its stop or end cut it): the model was told
// not to retry until told. A quiet notice: the next turn reads it.
func (h *Harness) movesLost() {
	if h.cfg.SessionFile == "" {
		return
	}
	f := MovesFile(h.cfg.SessionFile)
	b, err := os.ReadFile(f)
	if err != nil {
		return
	}
	_ = os.Remove(f)
	var words []string
	if json.Unmarshal(b, &words) != nil {
		return
	}
	for _, w := range words {
		h.tell("The question to allow "+w+" was lost on restart; ask again if still needed (run the same dunctl agent run).", false, false, "")
	}
}

// pendingWords is a spawn's move waiting on the person, as the model
// reads it: no retry until told, or the session's own model now.
func pendingWords(m modelperm.Move) string {
	return m.What + " on " + m.To + ": waiting on the person to allow " + m.To + " (" + m.Reason() + "); don't retry until told. " +
		"Use the session's model (leave --model and --tier out), or wait: the person's answer arrives as a message."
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
