package harness

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/tokenmeter"
)

// toolFormat selects how tool calls travel, from DUN_TOOL_FORMAT.
//
// Native (default) uses the provider's tool_calls. "heredoc" carries calls as
// grammar-constrained text in ordinary content, parsed client-side.
//
// Reach for heredoc when the provider's own format loses data. Measured on Qwen3:
// a tool argument containing `</parameter>` comes back truncated at the
// delimiter, and the truncation is the MODEL's — visible with the server's parser
// bypassed — so no template or provider fix reaches it. It is also cheaper: 42%
// fewer prompt tokens and 8% fewer generated on a four-tool set.
//
// It REQUIRES a provider that accepts `grammar`, and llama.cpp refuses a grammar
// alongside `tools`, which is why this leaves the native path rather than
// extending it. Check first:  corrallm features <model>
func toolFormat() agent.ToolFormat {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DUN_TOOL_FORMAT"))) {
	case "heredoc":
		log.Print("dun: DUN_TOOL_FORMAT=heredoc — tool calls travel as " +
			"grammar-constrained content, not the provider's tool_calls. Requires " +
			"grammar support; verify with `corrallm features <model>`.")
		return agent.ToolFormatHeredoc
	case "", "native":
		return agent.ToolFormatNative
	default:
		log.Printf("dun: unknown DUN_TOOL_FORMAT=%q, using native",
			os.Getenv("DUN_TOOL_FORMAT"))
		return agent.ToolFormatNative
	}
}

// verbatimToolResults passes tool-result content to the model byte for byte,
// including chat-template control tokens, from DUN_VERBATIM_TOOL_RESULTS.
//
// OFF by default, because a tool result is prompt, not data. dun reads files all
// day, and `<|im_start|>` in any of them — a log, a README, a document about the
// chat template — is a real control token (one token, not eleven characters), so
// a stock template renders it as a genuine turn boundary. Measured: the rendered
// turn sequence gains a SYSTEM message sourced from disk.
//
// Turn it on ONLY against a server whose template neutralizes those tokens
// itself, which is the better place for the fix: it costs nothing there and
// protects every client. ml-kit/templates/probe.py grades a template for exactly
// this; qwen3-hardened.jinja passes it.
func verbatimToolResults() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DUN_VERBATIM_TOOL_RESULTS"))) {
	case "1", "true", "yes", "on":
		log.Print("dun: DUN_VERBATIM_TOOL_RESULTS is set — tool results go to the model " +
			"unescaped. This is only safe if the server's chat template neutralizes " +
			"control tokens; otherwise file contents can forge a turn.")
		return true
	}
	return false
}

// contextWindower is agentkit's "ask the server how big the window is"
// capability, named as an interface so this asserts on the CAPABILITY rather
// than on *llm.Client, and so a test can supply one.
//
// The window comes from the environment (DUN_CONTEXT_TOKENS) if it is set, and
// from the SERVER if it is not. 0 → no shaping at all, and that remains the
// answer when neither can say.
//
// This used to read the environment only, justified by "no probe can tell a 32k
// window from a 180k one without minutes of multi-megabyte requests". That was
// true of PROBING and is not true of asking: llama.cpp states the number at
// /props as default_generation_settings.n_ctx, and agentkit's ContextWindow
// reads it in one request — including through corrallm's /upstream form.
// Measured: Qwen3-6-27B-MPT answers 220160. Making somebody type a number the
// server will hand over is not a safe default, it is a chore with a wrong
// answer available.
//
// The distinction the warning below is really about is GUESSING versus ASKING.
// A guessed window that is too low compacts a large context for nothing; a
// stated one is a measurement. Unlike the tokenizer lookup, ContextWindow
// caches nothing, so a timeout here costs this session its shaping and poisons
// no later call — which is why a short bound is safe here and is not there.
//
// "0 → no shaping" was the INTENT here from the start, but agentkit read a zero
// budget as a budget of zero tokens, so the default path compacted on every
// single turn. Two real sessions: 45 folds in 29 minutes and 38 in 7, each fold
// an LLM call, leaving 5 and 7 surviving entries. Fixed in the Shaper (a
// non-positive budget is now explicitly unbudgeted); the note is here because
// this is where the 0 comes from and a future "sensible default" would walk
// straight back into it.
type contextWindower interface {
	ContextWindow(ctx context.Context) (int, bool)
}

// contextWindowTimeout bounds the one request. Short on purpose: it runs during
// Start, and an endpoint that will not answer promptly should cost this session
// its shaping, not its startup.
const contextWindowTimeout = 10 * time.Second

// windowRetries bounds the re-asking. Six, spread by doubling, spans a long
// session while costing an endpoint that will NEVER state a window at most six
// timeouts over its whole life.
const windowRetries = 6

// windowTokens is the whole context as currently known, 0 while nobody has
// stated one.
func (h *Harness) windowTokens() int { return int(h.window.Load()) }

// outputLimit is the endpoint's known output ceiling from the capability record
// (limits.output), 0 when unknown. A request's max_tokens never goes above it.
func (h *Harness) outputLimit() int {
	if h == nil {
		return 0
	}
	c, ok := h.client.(interface{ Capabilities() llm.Capabilities }) // an *llm.Client; fakes have none
	if !ok {
		return 0
	}
	n, _ := c.Capabilities().OutputLimit()
	return n
}

// ensureWindow re-asks for the window when the session is running without one.
//
// Startup asking used to be one shot: a single request, 10 seconds, and a miss
// cost the session its shaping and its generation cap for the rest of its life
// — silently, behind one log line. That is not a hypothetical. A resumed session
// asked at a moment the model was asleep, got no answer, and then ran a 187,003-
// token prompt against a 188,160-token window with nothing armed to notice: the
// same failure the whole overflow ladder exists to prevent, one layer up. The
// endpoint answered in 38ms when asked again three minutes later.
//
// So the ask is retried from the context builder — the one place that runs
// before every request, on the turn's goroutine — and the window is adopted
// mid-session the moment it can be had. Both halves arm together, because both
// are computed from h.window a few lines below.
//
// The backoff is in BUILDS rather than seconds because a build is what a missed
// window costs: waiting a fixed minute is either idle time on a session mid-turn
// or a needless timeout on one that is idle. Doubling means a brief blip is
// recovered from almost at once and a permanently silent endpoint is asked six
// times and then left alone.
func (h *Harness) ensureWindow(ctx context.Context) {
	if h.windowRunner == nil {
		return // a window is known, or asking has been given up
	}
	if h.windowSkip > 0 {
		h.windowSkip--
		return
	}
	h.windowAsks++
	if n, src := h.askWindow(ctx, h.windowRunner); n > 0 {
		h.window.Store(int64(n))
		h.windowSrc = src
		h.windowRunner = nil
		log.Printf("dun: context window resolved mid-session (ask %d since startup) — shaping "+
			"and the generation cap are armed from this round on", h.windowAsks)
		logWindow(n, src)
		if h.cfg.OnWindow != nil {
			h.cfg.OnWindow()
		}
		return
	}
	if h.windowAsks >= windowRetries {
		h.windowRunner = nil
		log.Printf("dun: gave up asking for the context window after %d attempts — this session "+
			"runs unshaped and uncapped; set DUN_CONTEXT_TOKENS to arm it", h.windowAsks)
		return
	}
	h.windowSkip = 1 << (h.windowAsks - 1) // 1, 2, 4, 8, 16 builds
}

// askWindow asks for the window and says WHERE the answer came from, or returns
// 0 when nobody could state one. Silent, because it is asked repeatedly: the
// callers below do the logging, once per outcome rather than once per attempt.
func (h *Harness) askWindow(ctx context.Context, runner any) (int, string) {
	if v := os.Getenv("DUN_CONTEXT_TOKENS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			log.Printf("dun: ignoring invalid DUN_CONTEXT_TOKENS=%q", v)
		} else {
			return n, "DUN_CONTEXT_TOKENS"
		}
	}
	if n := savedWindow(h.cfg.Endpoint); n > 0 {
		return n, "the window set for " + h.cfg.Endpoint.Model + " (/context config --max)"
	}
	// The model list is asked beside /props rather than after it (probes.go):
	// at a remote gateway, which has no /props, it is the answer, and it
	// waited behind four failed reads. It is used only when /props states no
	// window, so /props still wins; each keeps its own timeout.
	lctx, lcancel := context.WithTimeout(ctx, contextWindowTimeout)
	defer lcancel()
	listed := make(chan int, 1)
	go func() { listed <- listedWindow(lctx, h.cfg.Endpoint) }()
	cctx, cancel := context.WithTimeout(ctx, contextWindowTimeout)
	defer cancel()
	if readsProps(runner, h.cfg.Endpoint) {
		// agentkit's ContextWindow by its own rule, off the one walk the
		// replay decision reads too (probes.go).
		if r := endpointProps(cctx, h.cfg.Endpoint); r.window > 0 {
			return r.window, "the server's /props"
		}
	} else if w, ok := runner.(contextWindower); ok {
		if n, ok := w.ContextWindow(cctx); ok && n > 0 {
			return n, "the server's /props"
		}
	}
	if n := <-listed; n > 0 {
		return n, "the server's model list"
	}
	return 0, ""
}

// contextWindow is the startup ask: the whole window, prompt and response
// together. 0 = nobody could say YET, which leaves shaping and generation caps
// unavailable until ensureWindow gets an answer.
func (h *Harness) contextWindow(ctx context.Context, runner any) int {
	n, src := h.askWindow(ctx, runner)
	return h.adoptWindow(n, src)
}

// adoptWindow says the startup ask's answer and keeps where it came from.
func (h *Harness) adoptWindow(n int, src string) int {
	if n > 0 {
		h.windowSrc = src
		return logWindow(n, src)
	}
	log.Printf("dun: no context window known — none set for this model (/context config --max), " +
		"and the server states none; no shaping and no generation cap until it answers, which " +
		"is asked again on the next build")
	return 0
}

// shapingBudget turns a window into the prompt's share of it: window - the
// response's reserve, capped by the per-model quality ceiling Q (/context
// config --ceiling). Pure: it is recomputed on every build (the fitted
// overhead moves), so it must not log.
//
// Invariant: shapingBudget(window) < window for every window > 0. Every
// branch below keeps it — window - the reserve is under window, the small-
// window fallback is half, and the ceiling is a cap on a value already under
// the window. TestContextBudget_BelowTheWindowHardLimit pins it: the 65k
// fold that failed outright was a prompt allowed to reach the window's hard
// limit, and WindowBudget.PromptBudget is derived from THIS call, so the two
// budget values cannot diverge.
//
// The ceiling is what shapes BIG-window models: on a 1M window nothing
// triggers until the prompt is near the window, and by then it is past where
// the model's quality was tuned. Q bounds the target the Shaper works to —
// LOD stubs and elision run against it first, and only if they do not get the
// prompt down to it does the fold run (the Shaper's ladder order).
func shapingBudget(window int) int {
	if window <= 0 {
		return 0
	}
	budget := window - outputReserve()
	if budget <= 0 {
		// A window smaller than one response's reservation. Shaping to a
		// non-positive budget means "unbudgeted" to the Shaper, which is worse
		// than shaping to something tight, so fall back to half the window —
		// the generation cap still bounds the other half. logWindow says so.
		budget = window / 2
	}
	if q := ceilingTokens(); q > 0 && q < budget {
		budget = q
	}
	return budget
}

// logWindow records WHERE the number came from. A session that thrashes should
// say in its own logs whether it was working from somebody's environment or
// from the server, because those are fixed in different places.
func logWindow(n int, source string) int {
	log.Printf("dun: context window %d tokens (from %s); reserving %d for the response, "+
		"shaping the prompt to %d (LOD stubs first, compaction last)",
		n, source, outputReserve(), shapingBudget(n))
	if q := ceilingTokens(); q > 0 && q < n-outputReserve() {
		log.Printf("dun: ceiling in force: the shape target is %d (min of window minus the "+
			"reserve and the --ceiling)", q)
	}
	if n-outputReserve() <= 0 {
		log.Printf("dun: that window is smaller than one response's reservation (%d) — "+
			"shaping the prompt to half of it instead; lower DUN_MAX_OUTPUT_TOKENS to give "+
			"the conversation more of it", outputReserve())
	}
	return n
}

// toolLOD maps each tool to the end of an old, oversized result its stub
// keeps. Keyed by the tool's real name: TestToolLOD_NamesAreRealTools fails if
// a tool is renamed out from under it, which would silently fall back to head.
func toolLOD() map[string]agent.LODKeep {
	return map[string]agent.LODKeep{
		"exec": agent.LODEnds,
	}
}

// foldKeepPct is the share of the target a fold leaves the prompt at: the
// newest entries stay verbatim up to it, and only the oldest are folded (USER
// 2026-11-18: fold only to ~55% of target). docs/compaction.md has the why.
const foldKeepPct = 55

// shaperPolicy is dun's shaping policy for a window (0 = not yet known).
//
// Assembled field by field rather than from agent.PolicyFor, because PolicyFor
// returns an EMPTY policy for an unknown window, and dun builds its Shaper
// before the window has been asked for (it is re-budgeted on every build — see
// measuredBuild). An empty policy would drop the LOD rung for exactly the
// sessions that start without a window. The cost of assembling it by hand is
// the bug aw4 had twice in one day: a field nobody set. TestShaperPolicy_
// CoversPolicyFor fails when agentkit's PolicyFor sets a field this leaves at
// zero, so a new agentkit knob is noticed rather than missed.
//
// foldUser is the provider's fold_user_into_tool_result (midreply.go).
func shaperPolicy(window int, foldUser bool) agent.ShaperPolicy {
	return agent.ShaperPolicy{
		BudgetTokens:           shapingBudget(window),
		VerbatimToolResults:    verbatimToolResults(),
		FoldUserIntoToolResult: foldUser,
		ToolFormat:             toolFormat(),
		LODTruncateAboveChars:  lodChars(), // /context config --tool-lod
		PreserveLastMessages:   6,
		PreserveLastToolCalls:  4,
		FoldKeepPct:            foldKeepPct,
		// After the first fold, a build under target stubs old big tool
		// results (agentkit v0.39.0), so the wide kept band does not fill the
		// window again soon. The boundary moves LODStep entries at a time:
		// the prompt cache breaks once per step. Pins, markers and the
		// pristine tail stay verbatim. USER (Carl) 2026-11-20: on. Not checked
		// live.
		FoldMidLOD: true,
		// One result, wherever it sits: LOD skips the preserved tail, so a huge
		// recent result is sent whole every round until it ages out. exec clips
		// at 20k itself (execInlineMax); node_read and MCP results did not.
		MaxToolResultChars: agent.DefaultMaxToolResultChars,
	}
}

// measuredBuild logs the size of the prompt the Shaper actually produced.
//
// Added because reasoning about context size from the SESSION FILE is
// unreliable: contents over 8 KiB are stored as blob references, so the JSONL
// reads ~187k chars for a conversation that materializes to ~715k. The only
// trustworthy number is the built message list, measured here.
//
// Logs the biggest message too: if a fold is not re-rooting the prompt, the
// giveaway is one surviving tool result still carrying tens of thousands of
// characters.
func measuredBuild(shaper *agent.Shaper, h *Harness) agent.ContextBuilder {
	meter := &h.meter
	return func(ctx context.Context, sessionID, system string) ([]llm.Message, error) {
		// The startup asks, when they are still out: the first request is
		// the first thing that needs the window (Start does not wait).
		if !h.probesIn() {
			h.turnPhase("model's context window")
			if !h.awaitProbes(ctx) {
				return nil, ctx.Err()
			}
		}
		h.turnPhase("prompt build") // the turn's ledger (timings.go)
		// A session that started without a window keeps asking for one. Here
		// rather than at startup only, because this runs before every request
		// and an endpoint that could not answer at 16:49 answers at 16:52.
		h.ensureWindow(ctx)
		// One build or fold at a time (Harness.foldMu): the budget below is
		// set on the shared Shaper, and the Build may fold.
		h.foldMu.Lock()
		defer h.foldMu.Unlock()
		// A refusal of the replayed field learned since the start turns it
		// off here (replayreasoning.go).
		replayLearnedOff(&shaper.Policy, h.client)
		// Re-budget before every build. The prompt's share of the window is
		// fixed, but what the Shaper is allowed to fill it with is that share
		// MINUS the per-request overhead the provider charges and our character
		// count cannot see — tool schemas above all. The overhead is measured,
		// so it arrives a few rounds in and moves; a budget set once at startup
		// would be over by exactly that much, forever. See promptMeter.
		if window := h.windowTokens(); window > 0 {
			if b := shapingBudget(window) - meter.Overhead(); b > 0 {
				shaper.Policy.BudgetTokens = b
			}
		}
		shaper.Policy.LODTruncateAboveChars = lodChars() // /context config --tool-lod, live
		// A fold in this build sends the round's own prefix (fold.go).
		shaper.SessionPrefix = sessionPrefix(h.Session, system)
		// Cold-cache boundary fold: if the gap since the last response exceeds
		// the provider's cache TTL and the prompt is over 0.5 × the shape
		// target, fold before building so the cold read is not paid for an
		// unshrunken prompt.
		h.tryColdCacheFold(ctx)
		// A failed fold falls back rather than ending the turn
		// (foldfallback.go).
		// After a weak fold, no fold until the history grows (foldbackoff.go).
		msgs, ok := h.backoffBuild(ctx, shaper, sessionID, system)
		if !ok {
			var err error
			if msgs, err = h.shapedBuild(ctx, shaper, sessionID, system); err != nil {
				return msgs, err
			}
		}
		h.cache.noteBuild(msgs, h.Session.Tools, time.Now())
		var toolSig tokenmeter.Sig
		if tb, err := json.Marshal(h.Session.Tools); err == nil {
			meter.NoteToolChars(len(tb))
			toolSig = sha256.Sum256(tb)
		}
		total, biggest, biggestRole := 0, 0, ""
		for _, m := range msgs {
			n := 0
			for _, s := range promptTexts(m) {
				n += len(s)
			}
			total += n
			if n > biggest {
				biggest, biggestRole = n, m.Role
			}
		}
		// What this request will actually cost the window: the text, plus the
		// constant. Both are needed here because the generation budget below is
		// window MINUS this, and leaving the constant out of it hands the
		// response room that is already spent.
		// Images too: the fit counts none (imagetokens.go).
		fam := h.imageFamily()
		est := meter.Overhead()
		for _, m := range msgs {
			est += msgEstimate(meter, fam, m)
		}
		// Hand the size to the meter BEFORE the round that will price it: the
		// provider's usage report arrives with no record of what was sent, so
		// the pairing is positional. This builder is the last thing to run
		// before streamChat, on the same goroutine, which is what makes that
		// safe. See internal/tokenmeter.
		sigs := make([]tokenmeter.Sig, len(msgs))
		for i, m := range msgs {
			sigs[i] = msgSig(m)
		}
		basis := responseBasis(meter, fam, msgs, sigs, toolSig, est)
		meter.NoteBuild(total, est)
		meter.NoteBuildSigs(sigs, toolSig)
		how := "estimated at 4 chars/token"
		if meter.Measured() {
			how = fmt.Sprintf("measured at %.2f chars/token", meter.CharsPerToken())
		}
		// Size the RESPONSE against the prompt that was just built, and send the
		// number. This is the only place both halves are known at once: the
		// window from startup, the prompt from the line above. See outbudget.go.
		// The response is sized against responseBasis, not the estimate:
		// sized against the estimate alone, a low estimate makes the endpoint
		// refuse prompt + max_tokens over the window.
		window := h.windowTokens()
		gen, ok := h.roundOpts(h.Session.ChatOpts, window, basis.Tokens)
		room := "no window known, response uncapped"
		if window > 0 {
			room = fmt.Sprintf("response capped at %d (%d left in the %d window by a prompt sized at %d: %s)",
				gen, window-basis.Tokens, window, basis.Tokens, basis)
			if !ok {
				room = fmt.Sprintf("ONLY %d left in the %d window by a prompt sized at %d (%s) — "+
					"below the %d floor; sending the floor and leaving the rest to the rescue and the overflow policy",
					window-basis.Tokens, window, basis.Tokens, basis, minOutputTokens)
			}
		}
		log.Printf("dun: built prompt: %d messages, %d chars (~%d tokens, %s); largest %d chars (%s); %s",
			len(msgs), total, est, how, biggest, biggestRole, room)
		// DUN_DUMP_PROMPT writes the exact message list to disk so a failing
		// call can be replayed verbatim against the provider. The 500 that a
		// bad tool call produces carries no finish_reason, so the only way to
		// see one is to re-issue the identical request ourselves.
		if dir := os.Getenv("DUN_DUMP_PROMPT"); dir != "" {
			if b, err := json.Marshal(msgs); err == nil {
				_ = os.MkdirAll(dir, 0o755)
				_ = os.WriteFile(filepath.Join(dir,
					fmt.Sprintf("prompt-%d.json", time.Now().UnixNano())), b, 0o644)
			}
		}
		return msgs, nil
	}
}

// promptBasis is the prompt size a response is sized against, and how it
// was reached, for the build line.
type promptBasis struct {
	Tokens int // what the response is sized against
	Est    int // the whole build's estimate
	// Anchored: Server is the provider's count for the first N messages
	// (the last priced prompt), Tail the estimate of the rest, Held the
	// margin on Tail.
	Anchored     bool
	Server, N    int
	Tail, NewMsg int
	Held         int // the margin on the estimate (whole build, or the tail)
}

func (b promptBasis) String() string {
	if b.Anchored {
		s := fmt.Sprintf("the server's %d for the %d messages it last priced, plus ~%d for %d new and %d held back for their estimate's error",
			b.Server, b.N, b.Tail, b.NewMsg, b.Held)
		if b.Tokens == b.Est {
			s += fmt.Sprintf(", under the whole estimate %d, which stands", b.Est)
		}
		return s
	}
	return fmt.Sprintf("the estimate %d plus %d held back for its error", b.Est, b.Held)
}

// responseBasis sizes the prompt for the response's sake: the window less
// this is the room max_tokens may take. aw4 i_1m955m4b00h4c0m3js2kke: the
// estimate (a chars/token fit) ran 3% and 6% low near a full window and
// the endpoint refused prompt + max_tokens.
//
//   - The build extends the last priced prompt (append-only, same tool
//     schemas): the provider's count for that prompt plus the estimate of
//     the new messages alone, plus the meter's Margin on THEM. Only the
//     tail's error is left. Never under the whole estimate: a count the
//     provider got wrong (a cache-only report, a mispaired round) must not
//     give the response more room than the estimate would have.
//   - Otherwise (the first build, a fold, an LOD step, a tool change):
//     the estimate plus the meter's Margin, the worst recent under-estimate
//     and never under minSlack (8%) of it.
//
// The Shaper's budget is not this: it shapes to the estimate. This narrows
// the response; it does not fold sooner.
func responseBasis(meter *tokenmeter.Meter, fam tokenmeter.ImageFamily, msgs []llm.Message, sigs []tokenmeter.Sig, tools tokenmeter.Sig, est int) promptBasis {
	b := promptBasis{Est: est}
	if server, n, ok := meter.Anchor(sigs, tools); ok && n <= len(msgs) {
		tail := 0
		for _, m := range msgs[n:] {
			tail += msgEstimate(meter, fam, m)
		}
		b.Anchored, b.Server, b.N, b.Tail, b.NewMsg = true, server, n, tail, len(msgs)-n
		b.Held = meter.Margin(tail)
		b.Tokens = max(server+tail+b.Held, est)
		return b
	}
	b.Held = meter.Margin(est)
	b.Tokens = est + b.Held
	return b
}

// promptTexts are the texts of one message the Shaper counts (agentkit's
// messageTokens): the content, replayed reasoning, and each tool call's name
// and arguments. The meter is fitted on these chars, so its ratio is the one
// the Shaper applies to them. Content alone left out every native tool
// call's arguments: a session whose calls wrote whole files (a heredoc, a
// write's content) measured 1.08 chars/token where its text is ~2-3, and the
// Shaper, which counts the arguments, estimated a 38k-token prompt at 176k
// and folded it, again and again (Terminal-Bench write-compressor,
// 2026-12-07; aw4 i_1m93t2q2g1kd5dwvqrav6b ask 3).
//
// A message with Parts (a user turn with images, a tool result with media)
// has its text there, and Content empty (agentkit render.go): the text
// parts are counted too.
func promptTexts(m llm.Message) []string {
	out := []string{m.Content}
	for _, p := range m.Parts {
		if p.Type == "text" && p.Text != "" {
			out = append(out, p.Text)
		}
	}
	if m.Reasoning != "" {
		out = append(out, m.Reasoning)
	}
	for _, tc := range m.ToolCalls {
		out = append(out, tc.Function.Name, tc.Function.Arguments)
	}
	return out
}

// boundaryFold runs one fold with the foldByBoundary cause. It returns the
// CompactionInfo and whether a fold happened. A nil shaper (a test harness
// that did not call Start) is a no-op. The caller holds foldMu.
func (h *Harness) boundaryFold(ctx context.Context) (agent.CompactionInfo, bool) {
	if h.shaper == nil {
		return agent.CompactionInfo{}, false
	}
	info, did, err := h.shaper.Compact(ctx, h.cacheSessionID())
	if err != nil || !did {
		h.foldEnd(err)
		return agent.CompactionInfo{}, false
	}
	h.noteCompactionCause(info, foldByBoundary)
	return info, true
}

// turnEndBoundaryFold folds at turn end when the prompt exceeds 0.7 × the
// shape target. Called from turnThenTriggers after the turn succeeds, so
// nothing is in flight and the cached prefix is intact. The mid-turn budget
// fold (the Shaper's own Compact in Build) remains as the safety rung.
func (h *Harness) turnEndBoundaryFold(ctx context.Context) {
	if h.shaper == nil {
		return
	}
	target := shapingBudget(h.windowTokens())
	if target <= 0 {
		return
	}
	if h.meter.LastPromptTokens() <= target*7/10 {
		return
	}
	log.Printf("dun: turn-end boundary fold: prompt %d tokens > 0.7 × %d target",
		h.meter.LastPromptTokens(), target)
	// After the turn, outside turnMu: a fork or the idle suggestion call can
	// build (and fold) meanwhile, so the fold takes foldMu.
	h.foldMu.Lock()
	defer h.foldMu.Unlock()
	h.boundaryFold(ctx)
}

// tryColdCacheFold folds before a build when the gap since the last response
// exceeds the provider's cache TTL and the prompt is over 0.5 × the shape
// target. Called from measuredBuild, just before shaper.Build, under foldMu.
func (h *Harness) tryColdCacheFold(ctx context.Context) {
	if h.shaper == nil {
		return
	}
	ttl := cacheTTLSeconds()
	if ttl <= 0 {
		return
	}
	gap, ok := h.cache.gapSinceLastResp(time.Now())
	if !ok || gap < time.Duration(ttl)*time.Second {
		return
	}
	target := shapingBudget(h.windowTokens())
	if target <= 0 {
		return
	}
	if h.meter.LastPromptTokens() <= target/2 {
		return
	}
	log.Printf("dun: cold-cache boundary fold: gap %s > TTL %ds, prompt %d tokens > 0.5 × %d target",
		gap, ttl, h.meter.LastPromptTokens(), target)
	h.boundaryFold(ctx)
}

// msgEstimate is one message's estimated cost: its texts at the meter's
// ratio plus its images by the family's pricing (imagetokens.go).
func msgEstimate(meter *tokenmeter.Meter, fam tokenmeter.ImageFamily, m llm.Message) int {
	n := imageTokens(fam, m)
	for _, s := range promptTexts(m) {
		n += meter.Estimate(s)
	}
	return n
}
