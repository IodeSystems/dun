package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/repairs"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// contextStats accumulates context usage data across the session for /context.
type contextStats struct {
	// Money and limits as the gateway reported them (cmd/dun/spend.go). nil
	// until the first usage or spend event.
	spend *proto.Spend
	// spendReport is the month's spend and budget in words, as the engine
	// last said (spend_report): billed when the account can read the report.
	// spendAsked is when the Spend tab last asked, zero before.
	spendReport string
	spendAsked  time.Time

	// Token usage (cumulative across all turns)
	totalTokens     int
	activeTokens    int // last reported active window size
	cachedTokens    int
	processedTokens int
	generatedTokens int
	turns           int

	// Compaction history
	compactions     int
	tokensCompacted int // total tokens saved by compaction

	// Recap history
	recaps          int
	entriesRecapped int
	charsRecapped   int

	// Tool result truncation (LOD)
	toolResults      int // total tool results seen
	resultsTruncated int // how many were LOD-truncated

	// How the window is divided, and how well that division is understood. See
	// harness.WindowBudget: /context used to itemise the pre-conversation cost in
	// five rows and be unable to say how big the window was, so a reader could
	// see WHAT was expensive and never whether it was close to the wall.
	window         int
	windowReserved int
	windowCap      int
	promptBudget   int
	promptTokens   int
	promptOverhead int
	charsPerToken  float64
	ratioMeasured  bool
	ratioRounds    int
	windowCuts     int
	windowFolds    int

	// System prompt + tool schemas. systemExact says whether these were counted
	// by the model's own tokenizer or estimated at ~4 chars/token — the two must
	// never render alike.
	systemTokens int
	systemExact  bool
	systemPrompt int
	systemShared int
	systemParts  []harness.ContextPart
	// The project rules' share of systemPrompt and their /rules mode ("" =
	// no rules).
	systemRules     int
	systemRulesMode string
	// systemFiles are the context files in systemRules, each estimated.
	systemFiles []harness.ContextPart

	// Out-of-band delivery: messages typed mid-turn that were queued into
	// a running turn rather than starting a new one.
	oobMessages int

	// Notifications delivered via the queue (smuggled into tool results
	// rather than triggering their own turn).
	notificationsSmuggled int

	// Tool calls injected by the host that appear as if the
	// model made them.
	forcedToolCalls int

	// Side calls — the LLM calls that are not the turn: /suggest predictions,
	// /rephrase rewrites, commit messages, rescue compactions. Per-kind running
	// totals carried on the usage event; the engine sends the whole map each
	// turn, so the read replaces rather than accumulates.
	sideCalls map[string]sideCallStats

	// Proactive RAG's cost, from the usage event's "surfacing" map (a session
	// total — the read replaces). nil until the first pass.
	surfacing map[string]float64

	// The prompt cache and prefix churn, from the usage event's "cache" map
	// (a session total — the read replaces). nil until the first build.
	cache map[string]any

	// Skill extraction's session totals, from the usage event's "skills"
	// map (harness SkillStats; the read replaces). nil while it is off and
	// nothing happened.
	skills map[string]any
}

// sideCallStats is one /context row: the per-kind totals for the calls that
// are not the conversation turn.
type sideCallStats struct {
	calls     int
	latencyMS int64
	lastMS    int64
	processed int
	cached    int
	generated int
	avgMS     int64
	tokPerS   float64
	cost      float64 // the reported costs; costCalls of the calls reported one
	cur       string
	costCalls int
}

// contextSlash is /context in this TUI (engineSlash): bare, the context
// screen; config alone, the picker (the flags with their values,
// contextChoices); config loops …, loop detection (cmd/dun/loopscmd.go);
// config with flags, the settings (ctxconfig). Another client sends the line
// and the engine answers bare /context with text (cmd/dun/contextview.go).
func (m *tuiModel) contextSlash(args []string) {
	if len(args) == 0 || !strings.EqualFold(args[0], "config") {
		m.openStats(statsContext)
		return
	}
	if len(args) == 1 {
		m.input.SetValue("/context config ")
		m.input.CursorEnd()
		m.paletteSel = 0
		return
	}
	id, action := "ctxconfig", strings.Join(args[1:], " ")
	if strings.EqualFold(args[1], "loops") {
		id, action = "loops", strings.Join(args[2:], " ")
	}
	if !m.proc.controlCmd(id, action) {
		m.append(StErr.Render("no engine right now — /reconnect first"))
	}
}

// configSlash is /config in this TUI (engineSlash): bare, the settings
// (showConfig); reset <role> and effort <tier> <value>, the roles window's
// x and e, through the same writer as the engine's /config
// (dunconfig.ApplyProviderOp). Here, not through the engine, as /model's
// picks: they must work when no engine can start. Another client sends the
// line and the engine answers (cmd/dun/configview.go).
func (m *tuiModel) configSlash(args []string) {
	switch {
	case len(args) == 0:
		m.showConfig()
	case len(args) == 2 && strings.EqualFold(args[0], "reset"):
		m.resetRole(args[1])
	case len(args) == 3 && strings.EqualFold(args[0], "effort"):
		m.setTierEffort(strings.ToLower(args[1]), args[2])
	default:
		m.append(StErr.Render(enginecmd.ConfigUsage))
	}
}

// showConfig appends the running session's LLM settings to the conversation.
// The wizard (`dun --setup`) is a terminal flow — bubbletea owns stdin here — so
// this is read-only + a pointer to it.
func (m *tuiModel) showConfig() {
	key := "(none)"
	if m.keySet {
		key = "set"
	}
	var b strings.Builder
	b.WriteString(stHeader.Render("LLM settings"))
	b.WriteString("\n  " + StDim.Render("provider: ") + m.provider)
	b.WriteString("\n  " + StDim.Render("url:   ") + m.url)
	b.WriteString("\n  " + StDim.Render("model: ") + StTool.Render(m.model))
	b.WriteString("\n  " + StDim.Render("key:   ") + key)
	b.WriteString("\n  " + StDim.Render("saved: ") + dunconfig.ConfigPath())
	b.WriteString("\n" + StDim.Render("use /model to switch models, or `dun --setup` to reconfigure"))
	m.append(b.String())
}

// sideCallBlock renders the per-kind stats for the LLM calls that are not the
// conversation turn. An empty map means no side calls this session (or an
// engine that predates the accounting), and the section says nothing at all —
// a "0 calls" row would be a fact about the absence of facts.
//
// Each row names what the kind IS in plain words, because the kind string is
// an engine identifier and a reader of /context should not have to know which
// helper "rescue" names. Latency shows the average and the last call — the
// average hides a slow one, the last one hides a fast streak; the two
// disagreeing is the interesting case. Tokens are per-kind running totals:
// processed/cached is the prompt the call re-read, generated is what it wrote.
// ctxLabelW is the label column of /context's aligned rows.
const ctxLabelW = 22

// ctxRow is one aligned /context row: the label padded to its column, the
// value, and a dim note after it. Labels longer than the column are cut, so
// a long server name cannot push its number out of line.
func ctxRow(label, value, note string) string {
	if lipgloss.Width(label) > ctxLabelW-1 {
		label = textfmt.Clip(label, ctxLabelW-1)
	}
	pad := strings.Repeat(" ", max(0, ctxLabelW-lipgloss.Width(label)))
	return "\n  " + StDim.Render(label+pad) + value + StDim.Render(note)
}

// ctxNum is a count for a /context row: grouped, right-aligned, so a column
// of numbers lines up on its last digit.
func ctxNum(n int) string { return fmt.Sprintf("%9s", numfmt.Grouped(n)) }
func sideCallBlock(s *contextStats) string {
	if len(s.sideCalls) == 0 {
		return ""
	}
	// Stable order: map iteration is random and a re-render of /context must
	// not shuffle its own rows.
	kinds := make([]string, 0, len(s.sideCalls))
	for k := range s.sideCalls {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)

	what := map[string]string{
		"suggest":  "next-message predictions (/suggest)",
		"rephrase": "prompt rewrites (/rephrase)",
		"commit":   "commit messages (/worktree commit)",
		"rescue":   "context rescue compaction",
		"fold":     "context budget compaction",
		"repaint":  "bug report redaction (/repaint report)",
		"learn":    "skill extraction (skills.extract)",
	}

	var b strings.Builder
	b.WriteString("\n\n  " + stHeader.Render("side calls"))
	b.WriteString(StDim.Render(" — LLM calls that are not the turn"))
	for _, k := range kinds {
		r := s.sideCalls[k]
		label := k
		if w, ok := what[k]; ok {
			label = k + " (" + w + ")"
		}
		b.WriteString("\n  " + StDim.Render(numfmt.Commaf("%-12s", label)))
		b.WriteString(textfmt.Plural(r.calls, "call"))
		if r.calls > 0 {
			b.WriteString(StDim.Render(numfmt.Commaf(" · avg %d ms · last %d ms", r.avgMS, r.lastMS)))
		}
		tok := StDim.Render(numfmt.Commaf(" · %d proc / %d cached / %d gen", r.processed, r.cached, r.generated))
		if r.tokPerS > 0 {
			tok += numfmt.Commaf(" · %.0f tok/s", r.tokPerS)
		}
		if r.costCalls > 0 {
			tok += " · " + smallMoney(r.cost, r.cur)
		}
		b.WriteString(tok)
	}
	return b.String()
}

// windowBlock renders how the context window is divided.
//
// The section /context was missing, and the reason the failure it describes went
// unnoticed for a whole session: the old view could itemise the pre-conversation
// cost across five rows and could not say how big the window was, so a reader
// could see WHAT was expensive without ever seeing whether it was near the wall.
//
// Every figure here says where it came from. A token count that is measured and
// one that is the 4-chars-per-token default must never render alike — that
// equivalence is precisely what let a 31%-low estimate pass for a measurement
// until the endpoint refused to generate.
func windowBlock(s *contextStats) string {
	var b strings.Builder
	b.WriteString("\n\n  " + stHeader.Render("window"))
	if s.window <= 0 {
		// Not an absence of data — a STATE, and the one the yscr session ran in.
		// With no window there is nothing to shape against and no cap to send,
		// so the model generates until the endpoint stops it.
		b.WriteString("\n  " + StDim.Render("size:       ") + "not stated" +
			StDim.Render(" — no shaping, and no cap on a response"))
		b.WriteString("\n  " + StDim.Render("set DUN_CONTEXT_TOKENS, or use a server that states one."))
		return b.String()
	}

	pct := func(n int) string { return numfmt.Commaf(" (%d%%)", n*100/s.window) }
	b.WriteString("\n  " + StDim.Render("size:       ") + numfmt.Commaf("%d tokens", s.window))
	if s.promptTokens > 0 {
		b.WriteString("\n  " + StDim.Render("prompt:     ") +
			numfmt.Commaf("%d of %d budget", s.promptTokens, s.promptBudget) + StDim.Render(pct(s.promptTokens)))
	} else {
		b.WriteString("\n  " + StDim.Render("prompt:     ") +
			numfmt.Commaf("%d budget", s.promptBudget) + StDim.Render(" (nothing built yet)"))
	}
	if s.promptOverhead > 0 {
		// Charged once per REQUEST and invisible in any message, which is why it
		// gets its own row rather than being folded into the prompt: it is the
		// term a single chars-per-token ratio smears across the conversation.
		b.WriteString("\n  " + StDim.Render("  overhead: ") + numfmt.Commaf("%d", s.promptOverhead) +
			StDim.Render(" (schemas + template, once)"))
	}
	b.WriteString("\n  " + StDim.Render("response:   ") + numfmt.Commaf("%d reserved", s.windowReserved) +
		StDim.Render(numfmt.Commaf(" (cap %d + margin)", s.windowCap)))
	if s.promptTokens > 0 {
		free := s.window - s.promptTokens
		row := "\n  " + StDim.Render("room now:   ") + numfmt.Commaf("%d", free)
		if free < s.windowReserved {
			// The prompt has grown into the response's reservation. This is the
			// state a cut comes out of, so it is called out rather than left for
			// the reader to subtract.
			row += stNote.Render("  ← below the reservation")
		}
		b.WriteString(row)
	}

	how := StDim.Render(numfmt.Commaf(" (default — nothing measured yet; %d rounds)", s.ratioRounds))
	if s.ratioMeasured {
		how = StDim.Render(numfmt.Commaf(" (measured over %d rounds)", s.ratioRounds))
	}
	b.WriteString("\n  " + StDim.Render("ratio:      ") + numfmt.Commaf("%.2f chars/token", s.charsPerToken) + how)

	if s.windowCuts > 0 {
		// A cut is the budget having been WRONG, so it belongs here and not with
		// the compaction counters.
		what, plural := numfmt.Commaf("%d", s.windowCuts), " replies stopped for room"
		if s.windowCuts == 1 {
			plural = " reply stopped for room"
		}
		if s.windowFolds > 0 {
			what += numfmt.Commaf(" (%d folded)", s.windowFolds)
		}
		b.WriteString("\n  " + StDim.Render("cut short:  ") + what + StDim.Render(plural))
	}
	b.WriteString("\n  " + StDim.Render("the size is the server's when it states one; DUN_CONTEXT_TOKENS overrides it (the startup log names the source)"))
	return b.String()
}

// usageText is /usage's Usage tab: this session's tokens, side calls,
// surfacing, cache, and cost & limits.
func (m *tuiModel) usageText() string {
	s := &m.ctxStats
	var b strings.Builder
	b.WriteString("  " + stHeader.Render("tokens"))
	b.WriteString("\n  " + StDim.Render("processed:  ") + numfmt.Commaf("%d", s.processedTokens))
	b.WriteString("\n  " + StDim.Render("generated:  ") + numfmt.Commaf("%d", s.generatedTokens))
	b.WriteString("\n  " + StDim.Render("cached:     ") + numfmt.Commaf("%d", s.cachedTokens))
	b.WriteString("\n  " + StDim.Render("total:      ") + numfmt.Commaf("%d", s.totalTokens))
	b.WriteString("\n  " + StDim.Render("active:     ") + numfmt.Commaf("%d", s.activeTokens) + StDim.Render(" (last turn's window)"))
	b.WriteString("\n  " + StDim.Render("turns:      ") + numfmt.Commaf("%d", s.turns))

	b.WriteString(sideCallBlock(s))
	b.WriteString(skillBlock(s))
	if m.repairsRep != nil && m.repairsRep.Skills != nil {
		b.WriteString("\n\n  " + stHeader.Render("skill extraction this month") + StDim.Render(" — every session, from the stats ledger") + "\n")
		b.WriteString(repairs.RenderSkills(m.repairsRep.Skills, tuiStyle))
	}
	b.WriteString(surfacingBlock(s))
	b.WriteString(cacheBlock(s))
	b.WriteString(costBlock(s, time.Now()))
	return b.String()
}

// contextText is /context's Context tab: the window, what fills it (the
// system prompt's parts, the conversation), and what shaped it.
func (m *tuiModel) contextText() string {
	s := &m.ctxStats
	var b strings.Builder
	b.WriteString(strings.TrimPrefix(windowBlock(s), "\n\n"))

	b.WriteString("\n\n  " + stHeader.Render("conversation"))
	b.WriteString("\n  " + StDim.Render("blocks:     ") + numfmt.Commaf("%d", len(m.convo)))
	b.WriteString("\n  " + StDim.Render("tools:      ") + numfmt.Commaf("%d", len(m.tools)))

	b.WriteString("\n\n  " + stHeader.Render("context shaping"))
	if s.compactions > 0 {
		b.WriteString("\n  " + StDim.Render("compactions: ") + numfmt.Commaf("%d", s.compactions) + StDim.Render(" · saved ") + numfmt.Commaf("%d tokens", s.tokensCompacted))
	} else {
		b.WriteString("\n  " + StDim.Render("compactions: ") + "0")
	}
	if s.recaps > 0 {
		b.WriteString("\n  " + StDim.Render("recaps:      ") + numfmt.Commaf("%d", s.recaps) + StDim.Render(" · ") + numfmt.Commaf("%d entries, %d chars → disk", s.entriesRecapped, s.charsRecapped))
	} else {
		b.WriteString("\n  " + StDim.Render("recaps:      ") + "0")
	}

	b.WriteString("\n\n  " + stHeader.Render("tool results"))
	b.WriteString("\n  " + StDim.Render("total:      ") + numfmt.Commaf("%d", s.toolResults))
	if s.resultsTruncated > 0 {
		b.WriteString("\n  " + StDim.Render("truncated:  ") + numfmt.Commaf("%d", s.resultsTruncated) + StDim.Render(" (LOD-capped at 4000 chars)"))
	} else {
		b.WriteString("\n  " + StDim.Render("truncated:  ") + "0")
	}

	b.WriteString("\n\n  " + stHeader.Render("system"))
	if s.systemTokens > 0 {
		how := " (estimated)"
		if s.systemExact {
			how = " (counted by the model's tokenizer)"
		}
		b.WriteString(ctxRow("prompt + schemas", ctxNum(s.systemTokens), " tokens"+how))
		// The breakdown is the point: one number says the total is large, and
		// these rows say which part to go and fix.
		if s.systemPrompt > 0 {
			b.WriteString(ctxRow("  system prompt", ctxNum(s.systemPrompt), ""))
		}
		// Part of the system prompt, not beside it: the project rules are the
		// one piece of it a user can change (/rules), so they get a row.
		if s.systemRulesMode != "" {
			b.WriteString(ctxRow("    project rules", ctxNum(s.systemRules), " (/rules "+s.systemRulesMode+")"))
		}
		for _, p := range s.systemParts {
			b.WriteString(ctxRow("  "+p.Name, ctxNum(p.Tokens), ""))
		}
		// Cost no single row owns — the provider's tool-use preamble, charged
		// once for declaring any tool at all. Shown only when there is some, and
		// named rather than folded into a server's row, because it does not go
		// away by turning one server off.
		if s.systemShared > 0 {
			b.WriteString(ctxRow("  tool-use overhead", ctxNum(s.systemShared), " (provider, shared)"))
		}
		if s.systemExact && len(s.systemParts) > 1 {
			b.WriteString("\n    " + StDim.Render("per-row figures are marginal: what you would save by removing that row."))
		}
	} else {
		b.WriteString(ctxRow("prompt + schemas", "not reported", ""))
	}

	b.WriteString("\n\n  " + stHeader.Render("out-of-band"))
	b.WriteString("\n  " + StDim.Render("queued msgs:    ") + numfmt.Commaf("%d", s.oobMessages) + StDim.Render(" (delivered mid-turn)"))
	if s.notificationsSmuggled > 0 {
		b.WriteString("\n  " + StDim.Render("notifications:  ") + numfmt.Commaf("%d", s.notificationsSmuggled) + StDim.Render(" (smuggled via queue)"))
	}
	if s.forcedToolCalls > 0 {
		b.WriteString("\n  " + StDim.Render("forced calls:   ") + numfmt.Commaf("%d", s.forcedToolCalls) + StDim.Render(" (host-injected)"))
	}

	return b.String()
}

// readSystemCost decodes the pre-conversation cost off an event carrying it —
// context_cost at startup, usage after a turn. Shared by both so the two can
// never drift into disagreeing about the same numbers.
func (s *contextStats) readSystemCost(ev map[string]any) {
	v := evNum(ev["system_tokens"])
	if v <= 0 {
		return
	}
	s.systemTokens = int(v)
	s.systemExact, _ = ev["system_exact"].(bool)
	s.systemPrompt = int(evNum(ev["system_prompt"]))
	s.systemShared = int(evNum(ev["system_shared"]))
	s.systemParts = evParts(ev["system_parts"])
	s.systemRules = int(evNum(ev["system_rules"]))
	s.systemRulesMode = str(ev["system_rules_mode"])
	s.systemFiles = evParts(ev["system_files"])
}

// readWindow decodes the window division off an event carrying it — context_cost
// at startup, usage after every turn. A window of 0 IS the message ("nobody
// stated one"), so unlike readSystemCost this does not bail on a zero.
func (s *contextStats) readWindow(ev map[string]any) {
	if _, ok := ev["window"]; !ok {
		return // an older event, or one from a path that does not carry it
	}
	s.window = int(evNum(ev["window"]))
	s.windowReserved = int(evNum(ev["window_reserved"]))
	s.windowCap = int(evNum(ev["window_cap"]))
	s.promptBudget = int(evNum(ev["prompt_budget"]))
	s.promptTokens = int(evNum(ev["prompt_tokens"]))
	s.promptOverhead = int(evNum(ev["prompt_overhead"]))
	s.charsPerToken = evNum(ev["chars_per_token"])
	s.ratioMeasured, _ = ev["ratio_measured"].(bool)
	s.ratioRounds = int(evNum(ev["ratio_rounds"]))
	s.windowCuts = int(evNum(ev["window_cuts"]))
	s.windowFolds = int(evNum(ev["window_folds"]))
}

// readSurfacing decodes proactive RAG's totals off a usage event. Like
// readSideCalls, a missing field keeps the last snapshot.
func (s *contextStats) readSurfacing(ev map[string]any) {
	v, ok := ev["surfacing"].(map[string]any)
	if !ok {
		return
	}
	s.surfacing = make(map[string]float64, len(v))
	for k, x := range v {
		s.surfacing[k] = evNum(x)
	}
}

// surfacingBlock is the /context section for proactive RAG. The carried line
// is the point of it: a surfaced entry is re-sent every round until a fold
// drops it, so "appended" understates the cost and "carried" is what it has
// actually been in prompt tokens. Empty before the first pass.
func surfacingBlock(s *contextStats) string {
	if s.surfacing == nil {
		return ""
	}
	f := func(k string) int { return int(s.surfacing[k]) }
	entries := func(n int) string {
		if n == 1 {
			return "1 entry"
		}
		return numfmt.Commaf("%d entries", n)
	}
	var b strings.Builder
	b.WriteString("\n\n  " + stHeader.Render("surfacing"))
	b.WriteString(StDim.Render(" — proactive RAG added to the conversation"))
	b.WriteString("\n  " + StDim.Render("passes:     ") + numfmt.Commaf("%d", f("passes")) +
		StDim.Render(numfmt.Commaf(" · avg %d ms · last %d ms", f("avg_ms"), f("last_ms"))))
	b.WriteString("\n  " + StDim.Render("surfaced:   ") + numfmt.Commaf("%d of %d found", f("surfaced"), f("found")))
	b.WriteString("\n  " + StDim.Render("appended:   ") + numfmt.Commaf("%s · %d bytes · ~%d tok", entries(f("entries")), f("bytes"), f("tokens")))
	b.WriteString("\n  " + StDim.Render("in history: ") + numfmt.Commaf("%s · ~%d tok", entries(f("in_history_entries")), f("in_history")) +
		StDim.Render(" (re-sent every round)"))
	b.WriteString("\n  " + StDim.Render("carried:    ") + numfmt.Commaf("~%d tok", f("carried")) +
		StDim.Render(numfmt.Commaf(" over %s", textfmt.Plural(f("rounds"), "round"))))
	return b.String()
}

// readCache keeps the usage event's "cache" map; a missing field keeps the
// last snapshot.
func (s *contextStats) readCache(ev map[string]any) {
	if v, ok := ev["cache"].(map[string]any); ok {
		s.cache = v
	}
}

// cacheBlock is the /context section for the prompt cache. Rounds are split by
// the build that preceded them, because the two causes of a miss need opposite
// fixes: a REWRITE is dun's shaping (fold, tool change, LOD step); a low hit
// on an APPEND-ONLY round means the server lost the slot in between. Empty
// before the first build.
func cacheBlock(s *contextStats) string {
	if s.cache == nil {
		return ""
	}
	n := func(m map[string]any, k string) int { return int(evNum(m[k])) }
	var b strings.Builder
	b.WriteString("\n\n  " + stHeader.Render("cache"))
	b.WriteString(StDim.Render(" — what the server re-read, by the build before each round"))
	b.WriteString("\n  " + StDim.Render("rounds:     ") + numfmt.Commaf("%d · %.0f%% hit", n(s.cache, "rounds"), evNum(s.cache["hit_pct"])) +
		StDim.Render(numfmt.Commaf(" · %d cached / %d processed", n(s.cache, "cached"), n(s.cache, "processed"))))
	classes, _ := s.cache["classes"].(map[string]any)
	rows := []struct{ key, label string }{
		{"first", "first"},
		{"back_to_back", "append <1s"},
		{"after_gap", "append, gap"},
		{"rewrite", "rewrite"},
	}
	for _, r := range rows {
		c, ok := classes[r.key].(map[string]any)
		if !ok {
			continue
		}
		b.WriteString("\n  " + StDim.Render(numfmt.Commaf("%-12s", r.label)) +
			numfmt.Commaf("%d · %.0f%% hit", n(c, "rounds"), evNum(c["hit_pct"])) +
			StDim.Render(numfmt.Commaf(" · %d processed", n(c, "processed"))))
	}
	b.WriteString("\n  " + StDim.Render("builds:     ") + numfmt.Commaf("%d · %d append-only", n(s.cache, "builds"), n(s.cache, "append_only")))
	causes := []string{"fold", "rehead", "recap", "tools", "other"}
	rw := 0
	for _, c := range causes {
		rw += n(s.cache, "rewrites_"+c)
	}
	if rw > 0 {
		var parts []string
		for _, c := range causes {
			parts = append(parts, numfmt.Commaf("%s %d", c, n(s.cache, "rewrites_"+c)))
		}
		b.WriteString("\n  " + StDim.Render("rewrites:   ") + numfmt.Commaf("%d", rw) +
			StDim.Render(numfmt.Commaf(" (%s) · %d chars re-sent", strings.Join(parts, " · "), n(s.cache, "resent_chars"))))
	}
	if rh := n(s.cache, "reheads"); rh > 0 {
		b.WriteString("\n  " + StDim.Render("re-headed:  ") + numfmt.Commaf("%d superseded reads", n(s.cache, "rehead_entries")) +
			StDim.Render(numfmt.Commaf(" · %d chars · in %d folds", n(s.cache, "rehead_chars"), rh)))
	}
	if last := n(s.cache, "last_chars"); last > 0 {
		b.WriteString("\n  " + StDim.Render("last build: ") + numfmt.Commaf("kept %d of %d chars", n(s.cache, "last_kept_chars"), last))
	}
	return b.String()
}

// readSideCalls decodes the per-kind side-call totals off a usage event. The
// engine sends the whole map (a session total, not a delta), so the read
// REPLACES the TUI's copy. An event without the field (an older engine, or a
// turn from before the first side call) leaves the previous snapshot in
// place: the last real numbers are still the best knowledge, and a section
// that blinks away on every turn is worse than one that lags.
func (s *contextStats) readSideCalls(ev map[string]any) {
	v, ok := ev["side_calls"].(map[string]any)
	if !ok {
		return
	}
	s.sideCalls = make(map[string]sideCallStats, len(v))
	for kind, row := range v {
		rm, ok := row.(map[string]any)
		if !ok {
			continue
		}
		s.sideCalls[kind] = sideCallStats{
			calls:     int(evNum(rm["calls"])),
			latencyMS: int64(evNum(rm["latency_ms"])),
			lastMS:    int64(evNum(rm["last_ms"])),
			processed: int(evNum(rm["processed"])),
			cached:    int(evNum(rm["cached"])),
			generated: int(evNum(rm["generated"])),
			avgMS:     int64(evNum(rm["avg_ms"])),
			tokPerS:   evNum(rm["tok_per_s"]),
			cost:      evNum(rm["cost"]),
			cur:       str(rm["cur"]),
			costCalls: int(evNum(rm["cost_calls"])),
		}
	}
}

// smallMoney is an amount that may be under a cent: four decimals below $1
// (a side call costs fractions of a cent), else numfmt.MoneyOf.
func smallMoney(v float64, cur string) string {
	if v < 1 && (cur == llm.CurrencyUSD || cur == llm.CurrencyUSDEstimate) {
		s := fmt.Sprintf("$%.4f", v)
		if cur == llm.CurrencyUSDEstimate {
			s = "~" + s + " est"
		}
		return s
	}
	return numfmt.MoneyOf(v, cur)
}

// readSkills keeps skill extraction's totals off a usage event; a missing
// field keeps the last snapshot.
func (s *contextStats) readSkills(ev map[string]any) {
	if v, ok := ev["skills"].(map[string]any); ok {
		s.skills = v
	}
}

// skillBlock is the Usage tab's skill extraction: the setting, how often it
// ran and what came of it, what it cost, and the review. Empty while it is
// off and nothing happened.
func skillBlock(s *contextStats) string {
	k := s.skills
	if k == nil {
		return ""
	}
	n := func(key string) int { return int(evNum(k[key])) }
	var b strings.Builder
	b.WriteString("\n\n  " + stHeader.Render("skill extraction"))
	b.WriteString(StDim.Render(" — skills.extract " + str(k["mode"]) + "; drafts await /skill drafts"))
	b.WriteString("\n  " + StDim.Render("episodes:   ") + numfmt.Commaf("%d held", n("episodes")))
	if d := n("dropped"); d > 0 {
		b.WriteString(StDim.Render(numfmt.Commaf(" · %d dropped (cap or hold)", d)))
	}
	b.WriteString("\n  " + StDim.Render("calls:      ") + numfmt.Commaf("%d fired · %d drafted · %d rejected", n("fired"), n("drafted"), n("rejected")))
	b.WriteString(StDim.Render(numfmt.Commaf(" · %d duplicate · %d skipped · %d failed", n("duplicate"), n("skipped"), n("failed"))))
	b.WriteString("\n  " + StDim.Render("tokens:     ") + numfmt.Commaf("%d proc / %d cached / %d gen", n("prompt"), n("cached"), n("generated")))
	if n("cost_calls") > 0 {
		b.WriteString("\n  " + StDim.Render("cost:       ") + smallMoney(evNum(k["cost"]), str(k["cur"])) +
			StDim.Render(numfmt.Commaf(" · reported by %d of %d calls", n("cost_calls"), n("fired"))))
	}
	b.WriteString("\n  " + StDim.Render("review:     ") + numfmt.Commaf("%d approved · %d rejected", n("approved"), n("declined")))
	return b.String()
}
