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
// Allow for this session, Deny), and the spawn or the call waits on the
// answer. A no, or nobody to ask (no Ask: headless; a round dun added),
// is a refusal the model reads, in words that say what to do instead. The
// person's own pick (/model, the composer's model) is not a move: it never
// comes here.

// moveApprovals are the person's answers that last the session: "for this
// session" yeses, and a side call's no (an automatic call cannot choose
// another model, so it is not asked again).
type moveApprovals struct {
	mu     sync.Mutex
	allow  map[string]bool // moveKey → yes
	denied map[string]bool // moveKey → no, kept for side calls only
}

func moveKey(kind, provider, model string) string { return kind + "\x00" + provider + "\x00" + model }

func (a *moveApprovals) has(m map[string]bool, k string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return m[k]
}

func (a *moveApprovals) set(deny bool, k string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.allow == nil {
		a.allow, a.denied = map[string]bool{}, map[string]bool{}
	}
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
	// keepDeny: a no lasts the session (side calls).
	keepDeny bool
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
	r := h.root()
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
	if h.root().moves.has(h.root().moves.allow, moveKey(kind, p, m)) {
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
	if provider == h.root().cfg.Provider {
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
	root := h.root()
	kinds := []string{}
	if m.Costlier {
		kinds = append(kinds, moveKey("cost", toP, toM)+"\x00"+fromP+"\x00"+fromM)
	}
	if m.NoZDR {
		kinds = append(kinds, moveKey("zdr", toP, toM))
	}
	need := kinds[:0:0]
	for _, k := range kinds {
		if root.moves.has(root.moves.denied, k) {
			return &moveError{msg: refusedWords(m, "the person refused it earlier this session", r.instead)}
		}
		if !root.moves.has(root.moves.allow, k) {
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
	if r.keepDeny {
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
