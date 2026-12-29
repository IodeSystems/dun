package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// RetryNote is one report about waiting on the provider, for a UI to render.
//
// dun retries at TWO levels and a user cannot be expected to care which:
//
//   - request scope — inside llm.Client, before any token is produced: a 429, a
//     5xx, a gateway that is not answering. The client already handled these
//     correctly and silently; this carries its narration out.
//   - turn scope — dun re-running the whole turn, for the faults the client
//     cannot retry: a stream that DIED MID-GENERATION (tokens were already
//     emitted, so the request is not resumable) or a client-level budget that ran
//     out. The turn resumes from persisted state, so completed tool calls are not
//     redone.
//
// Kind distinguishes "still trying" (transport/429/5xx/interrupted) from the two
// terminal kinds (recovered/giveup), which is all a banner needs: put it up, keep
// it current, take it down.
type RetryNote struct {
	Scope   string        `json:"scope"` // "request" | "turn"
	Kind    string        `json:"kind"`  // transport|429|5xx|interrupted|provider_fail|recovered|giveup
	Attempt int           `json:"attempt"`
	Status  int           `json:"status,omitempty"`
	Delay   time.Duration `json:"delay"`
	Elapsed time.Duration `json:"elapsed"`
	Budget  time.Duration `json:"budget"`
	Reason  string        `json:"reason"`
	Detail  string        `json:"detail,omitempty"` // the server's own message, when it sent one
	// Queue detail from a fair-share proxy's 429 (corrallm sends all of it): slots
	// busy of total, requests ahead, and the proxy's reason. Zero = not reported.
	Capacity int    `json:"capacity,omitempty"`
	InFlight int    `json:"in_flight,omitempty"`
	Waiting  int    `json:"waiting,omitempty"`
	Queue    string `json:"queue,omitempty"` // "rejected"|"queue-timeout"|"spill"|"exhausted"
	// ServerAsked: Delay is the server's own Retry-After, not our backoff guess.
	ServerAsked bool `json:"server_asked,omitempty"`
}

// Queued reports whether the provider described a queue worth showing.
func (n RetryNote) Queued() bool { return n.Capacity > 0 || n.Waiting > 0 }

// Retrying reports whether the note describes a wait in progress (as opposed to
// the recovery or the give-up that ends one).
func (n RetryNote) Retrying() bool { return n.Kind != "recovered" && n.Kind != "giveup" }

// String is the one-line form used for stderr and the TUI's scrollback.
func (n RetryNote) String() string {
	if n.Kind == "provider_fail" {
		// Reason ends at the attempt count; the wait is the tail.
		return fmt.Sprintf("%s in %s", n.Reason, n.Delay.Round(time.Second))
	}
	s := n.Reason
	if n.Retrying() && n.Delay > 0 {
		if n.ServerAsked {
			s += fmt.Sprintf(" — the provider asked for %s", n.Delay.Round(time.Second))
		} else {
			s += fmt.Sprintf(" — retrying in %s", n.Delay.Round(time.Second))
		}
	}
	if n.Detail != "" {
		s += ": " + n.Detail
	}
	return s
}

// providerFailNote converts agentkit's resend report (a round the provider
// ended with a failure finish_reason) into the note the UIs already render.
func providerFailNote(r agent.ProviderFailRetry) RetryNote {
	native := r.NativeFinishReason
	if native == "" {
		native = r.FinishReason
	}
	return RetryNote{Scope: "provider", Kind: "provider_fail", Attempt: r.Attempt, Delay: r.Wait,
		Reason: fmt.Sprintf("provider failed (native: %s), resending %d/%d", native, r.Attempt, r.Max)}
}

// noteFromEvent converts the client's own retry report into dun's shape.
func noteFromEvent(ev llm.RetryEvent) RetryNote {
	n := RetryNote{
		Scope: "request", Kind: string(ev.Kind), Attempt: ev.Attempt, Status: ev.Status,
		Delay: ev.Delay, Elapsed: ev.Elapsed, Budget: ev.Budget, Reason: ev.Reason,
		Detail: ev.Body, ServerAsked: ev.ServerAsked,
	}
	if ev.Unbounded() {
		n.Budget = 0 // "no ceiling" reads better as absent than as a century
	}
	// agentkit's transport give-up says "cannot reach the provider" for any
	// error it will not retry, a canceled context included: that is dun
	// ending the request (an interrupt, a stop, a move), not the provider.
	if ev.Kind == llm.RetryGiveUp && errors.Is(ev.Err, context.Canceled) {
		n.Reason = "the request was canceled (by dun, not the provider)"
	}
	if bp := ev.BP; bp != nil {
		n.Capacity, n.InFlight, n.Waiting, n.Queue = bp.Capacity, bp.InFlight, bp.Waiting, bp.Reason
		if line := spentBudgets(bp.Budgets); line != "" {
			n.Detail = line
		}
	}
	// The reason sentence already quotes the server's message on the paths where
	// there is one (5xx carries it, and a backpressure reason is built from the
	// same fields), so Detail would print it a second time in the same line.
	if n.Detail != "" && strings.Contains(n.Reason, n.Detail) {
		n.Detail = ""
	}
	return n
}

// spentBudgets names each spent budget and when it admits again, from a 402
// (corrallm: a calendar-day, calendar-month or total budget is gone). dun does
// not fall back to another model on a 402; the turn fails, and this line is
// what tells the user whose budget it was and when to come back.
func spentBudgets(bs []llm.SpentBudget) string {
	var parts []string
	for _, b := range bs {
		s := b.Summary
		if s == "" {
			s = strings.TrimSpace(b.Owner + " " + b.Window)
		}
		switch t, err := time.Parse(time.RFC3339, b.RoomAt); {
		case b.RoomAt == "":
			s += " — does not reset"
		case err != nil:
			s += " — resets " + b.RoomAt
		default:
			s += " — resets " + t.Local().Format("Mon Jan 2 15:04 MST")
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "; ")
}

// wireRetry routes an llm.Client's retry narration to cfg.OnRetry.
//
// Type-asserted rather than added to agent.LLMRunner: the hook is a property of
// THIS transport, and a caller who supplies some other runner simply gets no
// request-scope narration (the turn-scope retry below still reports).
func wireRetry(client agent.LLMRunner, onRetry func(RetryNote), onTicket func(string)) {
	if onRetry == nil && onTicket == nil {
		return
	}
	c, ok := client.(*llm.Client)
	if !ok {
		return
	}
	c.OnRetry = func(ev llm.RetryEvent) {
		// The ticket is the only part of a 429 worth REMEMBERING rather than
		// rendering: it is how the next attempt says "same caller". See
		// Harness.noteTicket.
		if onTicket != nil && ev.BP != nil && ev.BP.Ticket != "" {
			onTicket(ev.BP.Ticket)
		}
		if onRetry != nil {
			onRetry(noteFromEvent(ev))
		}
	}
}

// clientRetry is a request-scope retry note from the session's client: the
// ledger, the UI, and serverWaited when the server gave the wait.
func (h *Harness) clientRetry(n RetryNote) {
	if n.ServerAsked {
		h.serverWaited.Store(true)
	}
	h.noteRetryEvent(n)
	h.noteRetry(n)
}

// noteTicket remembers the id a fair-share proxy gave this attempt.
//
// Called from the llm client's retry hook, which runs on the request's own
// goroutine — hence the lock, even though runTurn reads it from the turn's.
func (h *Harness) noteTicket(t string) {
	h.ticketMu.Lock()
	h.ticket = t
	h.ticketMu.Unlock()
}

// takeTicket reads the remembered id; clear=true forgets it.
//
// FORGETTING MATTERS. corrallm derives queue age from the ticket's own mint
// time, so a ticket held past the turn it belongs to would keep claiming credit
// for waiting that ended minutes ago — a later, unrelated turn would jump the
// queue on a debt somebody else already paid. It is scoped to one turn for the
// same reason it exists: it names ONE attempt to get ONE answer.
func (h *Harness) takeTicket(clear bool) string {
	h.ticketMu.Lock()
	defer h.ticketMu.Unlock()
	t := h.ticket
	if clear {
		h.ticket = ""
	}
	return t
}

// carryTicket puts the remembered id on the ChatOpts the next round will copy,
// so a turn-scope retry reaches the proxy as the caller that was already
// waiting rather than as a newcomer.
//
// Mutating the shared *llm.ChatOpts is safe here for the same reason it is in
// applyGeneration: agent.Session copies it by value at the top of every chat
// round, and this runs on the turn's own goroutine immediately before that.
func (h *Harness) carryTicket() {
	if h.Session == nil || h.Session.ChatOpts == nil {
		return
	}
	h.Session.ChatOpts.RequestID = h.takeTicket(false)
}

// applyRetryPolicy lets an operator move the provider-retry policy without
// recompiling, since which values are right depends entirely on the endpoint:
//
//   - DUN_RETRY_BUDGET — wall-clock ceiling for retrying ONE request. A negative
//     duration means unbounded, which is the correct setting for a single-slot
//     local endpoint where a wait is not a delay but another attempt at the only
//     slot, and where the 5m default gives up mid-busy-spell.
//   - DUN_RETRY_5XX_ATTEMPTS — how many times a 5xx is retried. The library
//     default suits a chat turn; a long batch wants more, because one blip
//     outlasting the backoff otherwise fails the whole run.
//
// Both bound each other on purpose: the attempt cap stops a genuinely broken
// upstream, the budget stops a slow one.
//
// Precedence is env > config file > built-in default: an export in the shell
// wins for this process, and the persisted value (dunConfig.RetryBudget, set on
// Client.RetryBudget before Start) carries it across launches without the env
// var.
func applyRetryPolicy(client agent.LLMRunner) {
	c, ok := client.(*llm.Client)
	if !ok {
		return
	}
	if v := os.Getenv("DUN_RETRY_BUDGET"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.RetryBudget = d
			if d < 0 {
				log.Print("dun: DUN_RETRY_BUDGET is negative — retrying provider " +
					"backpressure with no wall-clock ceiling; only the session timeout " +
					"and ctrl+c stop it.")
			}
		} else {
			log.Printf("dun: ignoring invalid DUN_RETRY_BUDGET=%q", v)
		}
	}
	if v := os.Getenv("DUN_RETRY_5XX_ATTEMPTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			c.Retry5xxAttempts = n
		} else {
			log.Printf("dun: ignoring invalid DUN_RETRY_5XX_ATTEMPTS=%q", v)
		}
	}
}

// turnRetryPolicy is the backoff schedule + wall-clock budget for the turn-scope
// retry, taken from the LLM client so both levels obey ONE policy — including an
// operator's Client.RetryBudget override. A runner that is not an *llm.Client
// (a fake, a different transport) gets the same defaults a zero Client would.
//
// DUN_TURN_RETRY_BUDGET overrides the budget alone; "0" disables the turn-scope
// retry entirely (a mid-stream death then fails the turn immediately, as before).
func turnRetryPolicy(client agent.LLMRunner) (initial, max, budget time.Duration) {
	c, ok := client.(*llm.Client)
	if !ok {
		c = &llm.Client{}
	}
	initial, max, budget = c.RetryPolicy()
	// The persisted per-turn budget, set from config before Start: it is the
	// turn scope's own knob and must not ride on the request-scope RetryBudget.
	if c.TurnRetryBudget > 0 {
		budget = c.TurnRetryBudget
	} else if c.DisableTurnRetry {
		budget = 0
	}
	if v := os.Getenv("DUN_TURN_RETRY_BUDGET"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 {
			return initial, max, budget
		}
		budget = d
	}
	return initial, max, budget
}

// runTurn runs one turn, retrying the whole turn while the provider is the thing
// that failed.
//
// Why this layer exists at all: llm.Client retries everything up to the response
// headers, but once tokens are streaming a death is NOT resumable — readStream
// reports it as a stream error, agent.Session returns it, and before this dun
// printed one line and exited. That is the failure the user sees as "a generic
// connection error and dun dies".
//
// Retrying a turn is cheap and safe because the conversation is PERSISTED: the
// next attempt rebuilds context from the store, so tool calls that already ran
// are not run again — only the interrupted generation is redone. prepareAttempt runs
// before every attempt, which is what makes a message typed during the wait ride
// along with the retry instead of waiting for it.
func (h *Harness) runTurn(ctx context.Context, turn func(context.Context) (agent.TurnResult, error)) (agent.TurnResult, error) {
	// A server switch changed elsewhere (globally, or for the project) since
	// the last turn reaches this session here, before the lock: a rebuild
	// it causes applies now rather than after the turn.
	h.followServers(ctx)
	// Held for the whole turn so a concurrent /rag or /mcp cannot swap the
	// Session's tools mid-flight; the deferred unlock applies whatever the
	// command deferred (see Harness.applyTools).
	h.turnMu.Lock()
	// Per-turn compaction counters, for the note ("2nd fold this turn") and
	// for which cause the thrash warning blames; thrashing itself is weak
	// folds back to back (compaction.go), however many turns they span.
	h.compactMu.Lock()
	h.compactTurn, h.compactOverflow, h.compactBoundary = 0, 0, 0
	h.compactThrashSaid = false
	h.compactMu.Unlock()
	defer func() {
		h.turnMu.Unlock()
		if h.applyPending.Load() {
			h.applyTools()
		}
	}()
	initial, maxBackoff, budget := turnRetryPolicy(h.client)
	backoff := initial
	start := time.Now()
	deadline := start.Add(budget)
	// The ticket belongs to THIS turn. Cleared however the turn ends, so the
	// next one starts as itself rather than inheriting a claim on a queue place
	// this turn already used or abandoned.
	defer func() {
		h.takeTicket(true)
		if h.Session != nil && h.Session.ChatOpts != nil {
			h.Session.ChatOpts.RequestID = ""
		}
	}()
	var prevErr string // the last failed attempt's error text
	for attempt := 1; ; attempt++ {
		h.serverWaited.Store(false)
		h.prepareAttempt(ctx)
		// Before the attempt, not after the failure: the id may have been issued
		// during THIS attempt's own request-scope retries, and the next attempt
		// is the one that has to present it.
		h.carryTicket()
		res, err := turn(ctx)
		if err == nil {
			if attempt > 1 {
				h.retryTurn(RetryNote{Scope: "turn", Kind: "recovered", Attempt: attempt,
					Elapsed: time.Since(start), Budget: budget,
					Reason: fmt.Sprintf("recovered on attempt %d", attempt)})
			}
			return res, nil
		}
		// A cancelled context is the user (or --timeout) saying stop; retrying past
		// it is a bug. Checked explicitly because a cancelled request arrives here
		// wrapped in *url.Error, which satisfies net.Error and so LOOKS transient.
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return res, err
		}
		// A model refusing an image refuses it on every attempt, even when the
		// provider says so with a 5xx (llama.cpp without a projector).
		// A model the server will not serve ends the turn at once: the
		// request scope already retried the 503, and a turn retry only
		// repeats it until the budget runs out (12-26: 4m33s and 5m17s
		// against corrallm's "no backend available").
		if u := h.unservedModel(err); u != nil {
			return res, u
		}
		if budget <= 0 || !llm.TransientUpstream(err) || refusesImages(err) {
			return res, err
		}
		// The same HTTP answer (status and body) twice in a row is the same
		// fault: another attempt repeats it. A server that gave a Retry-After
		// set the pace itself and is exempt. Connection-level faults (refused,
		// reset, EOF, a mid-stream death, a timeout) are not answers: they
		// repeat word for word while corrallm restarts, which is when the turn
		// should retry to its budget.
		answered := statusInText.MatchString(err.Error())
		same := answered && attempt > 1 && err.Error() == prevErr && !h.serverWaited.Load()
		prevErr = ""
		if answered {
			prevErr = err.Error()
		}
		if same {
			h.retryTurn(RetryNote{Scope: "turn", Kind: "giveup", Attempt: attempt,
				Elapsed: time.Since(start), Budget: budget,
				Reason: fmt.Sprintf("gave up: the same error twice in a row: %v", err)})
			return res, fmt.Errorf("%w (the same error twice in a row; not retried again)", err)
		}
		if time.Now().Add(backoff).After(deadline) {
			h.retryTurn(RetryNote{Scope: "turn", Kind: "giveup", Attempt: attempt,
				Elapsed: time.Since(start), Budget: budget,
				Reason: fmt.Sprintf("gave up after %s and %d attempts: %v",
					time.Since(start).Round(time.Second), attempt, err)})
			// The caller sees only the final error; say how long dun tried and
			// which knob bounded it. %w keeps errors.Is/As on the cause.
			retries := attempt - 1
			unit := "times"
			if retries == 1 {
				unit = "time"
			}
			return res, fmt.Errorf("%w (retried %d %s over %s; turn_retry_budget %s)",
				err, retries, unit, time.Since(start).Round(time.Second), budget)
		}
		h.retryTurn(RetryNote{Scope: "turn", Kind: "interrupted", Attempt: attempt,
			Delay: backoff, Elapsed: time.Since(start), Budget: budget,
			Reason: fmt.Sprintf("the turn was interrupted — %s", transientReason(err)),
			Detail: err.Error()})
		if !turnRetrySleep(ctx, backoff) {
			return res, ctx.Err()
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// unservedModel is the error a person reads when the server will not serve
// the model, or nil. Two answers qualify:
//
//   - 503 whose body says "no backend available" (corrallm: no backend for
//     the model answered; the body is {"error":{"message":"no backend
//     available"}}, no type or code). It reaches runTurn only after the
//     request scope retried it.
//   - 404 whose body names the model (corrallm: `model "x" is disabled in
//     this configuration`, `unknown model "x"`).
//
// Matched on agentkit's text, "llm: status 503 (after 4 retries): <body>":
// agentkit keeps no typed error for these statuses.
func (h *Harness) unservedModel(err error) error {
	m := statusInText.FindStringSubmatchIndex(err.Error())
	if m == nil {
		return nil
	}
	text := err.Error()
	status, said := text[m[2]:m[3]], serverSaid(text[m[1]:])
	model := h.cfg.Endpoint.Model
	if q := quotedModel.FindStringSubmatch(said); q != nil {
		model = q[1]
	}
	if model == "" {
		model = "the model"
	}
	server := h.cfg.Provider
	if server == "" {
		server = "the provider"
	}
	var msg string
	switch {
	case status == "503" && strings.Contains(strings.ToLower(said), "no backend available"):
		msg = model + " has no backend on " + server
	case status == "404" && (strings.Contains(said, `model "`) ||
		(h.cfg.Endpoint.Model != "" && strings.Contains(said, h.cfg.Endpoint.Model))):
		msg = model + " is not served by " + server
	default:
		return nil
	}
	return &shownError{fmt.Sprintf("%s: pick another model with /model (%s said %s: %s)",
		msg, server, status, said), err}
}

// quotedModel is the model a 404 body names: `model "x" is disabled …`.
var quotedModel = regexp.MustCompile(`model "([^"]+)"`)

// serverSaid is the server's message in rest, the text after agentkit's
// "status NNN": error.message of a JSON body, else the text itself.
func serverSaid(rest string) string {
	if i := strings.Index(rest, ": "); i >= 0 {
		rest = rest[i+2:]
	}
	rest = strings.TrimSpace(rest)
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if i := strings.Index(rest, "{"); i >= 0 && json.Unmarshal([]byte(rest[i:]), &body) == nil && body.Error.Message != "" {
		return body.Error.Message
	}
	return rest
}

// transientReason is llm.TransientUpstreamReason, with a stall named: the
// library calls it "upstream transport fault". A stall reaches here only
// after output was forwarded (before that the client retries it within
// RetryBudget), so this is the one retry of it at turn scope, not a second.
// An *agent.EmptyReplyError is not transient: agentkit already ran its one
// repair round, and runTurn returns it at once.
func transientReason(err error) string {
	var stall *llm.StallError
	if errors.As(err, &stall) {
		return stallText(stall)
	}
	return llm.TransientUpstreamReason(err)
}

// retry delivers a note to the UI hook (nil-safe).
func (h *Harness) retry(n RetryNote) { h.noteRetry(n) }

// retryTurn is retry for runTurn's own retries, which are also ledger
// lines (repairs.go noteRetryEvent).
func (h *Harness) retryTurn(n RetryNote) {
	h.noteRetryEvent(n)
	h.retry(n)
}

// turnRetrySleep is the wait between turn attempts. A var so a test can exercise
// the loop without sitting out the real schedule; production never replaces it.
var turnRetrySleep = sleepOrCancel

// sleepOrCancel waits d, or returns false as soon as ctx ends.
func sleepOrCancel(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// LLMClient is the session's client when it is an *llm.Client (/retry tunes
// its retry settings live); nil for any other runner.
func (h *Harness) LLMClient() *llm.Client {
	c, _ := h.cfg.Client.(*llm.Client)
	return c
}
