package harness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/iodesystems/agentkit/agent"

	"github.com/iodesystems/dun/internal/numfmt"
)

// Recap — the model rewriting its own recent history.
//
// Compaction is the automatic answer to a full context window: a summarizer
// folds the oldest entries and the model has no say in it. Recap is the
// deliberate one. When a stretch of work went badly — a tool result nobody
// needed to keep, six attempts at the same fix, a misunderstanding that was
// corrected three turns later — the churn stays in the window forever, and
// every subsequent turn pays for it AND reads the wrong account of what
// happened.
//
// So the model replaces that stretch with what it now knows to be true. This is
// cheaper than compaction (no summarizer call), more accurate (the model
// writing it has the whole span in view), and it can fix the RECORD rather than
// merely shortening it — a misunderstanding removed here stops misleading every
// later turn.
//
// Three rules make it safe:
//
//   - It is VISIBLE, not confirmed. Recap used to stop and ask, and the prompt
//     was the wrong shape for it: the human is asked to approve a rewrite of a
//     span they would have to re-read to judge, in the middle of a turn they
//     asked for, and the honest answer is almost always "yes, obviously". A
//     question whose answer is never no is a delay, not a safeguard. So it
//     applies and REPORTS: the count, the citation, and the replacement text,
//     all readable in the scrollback after the fact. The safeguard is that
//     nothing is destroyed, which is the next rule.
//   - Nothing is DESTROYED. The subsumed entries move to a sidecar next to the
//     session file. They leave the context and the scrollback; they stay on disk,
//     because churn is the evidence you need to fix the tooling that produced it.
//   - Tool calls keep their PAIRS. A call whose result is dropped (or the
//     reverse) is the one shape a provider rejects outright, so the span is
//     checked before it is applied and refused if it would orphan one.
//   - It stays inside the CURRENT TURN. The span starts at or after the latest
//     user message and never crosses one, and words the user typed mid-turn
//     (lifted into a tool result) are carried into the summary verbatim. The
//     user's words are the record of intent; a paraphrase of a correction is
//     how a correction gets lost. Earlier turns are finished work, and making
//     them smaller is compaction's job, run by policy, not the model's
//     mid-task judgment (USER 2026-10-28).

// kindRecap is the citation left in the transcript: which sidecar holds what
// was removed. Filtered out of Context, so it costs the model nothing and never
// renders as conversation — it exists for whoever is reading the log later.
const kindRecap agent.EntryKind = "recap"

// recapSpan is what a recap would do, computed before anything is applied.
type recapSpan struct {
	Subsumes []agent.Entry
	Kept     []agent.Entry // preserved inside the span (tool pairs named by keep)
	Anchor   *agent.Entry  // the entry the phrase matched; nil = start of session
	Chars    int
	// Said is what the user typed mid-turn inside the span (lifted into tool
	// results in older logs, mid-turn user entries now), in order, word for
	// word: it goes into the summary unparaphrased.
	Said []string
	// Unmatched are keep terms that named nothing. Reported rather than
	// ignored: a model that asked to keep a result and silently lost it has
	// been told the opposite of the truth.
	Unmatched []string
	KeptCalls []string // tool names kept, for the confirmation
	// Removed are the calls that leave as a stub (recapstub.go), in order:
	// neither kept nor dropped.
	Removed []removedCall
	// DroppedCalls are the tool names drop matched: they leave with no stub.
	DroppedCalls  []string
	UnmatchedDrop []string
}

// planRecap works out which entries a recap would replace.
//
// The span is everything after the latest user message, or, with from, after
// the entry in this turn that from quotes — matched from the END backwards, so
// the phrase a model remembers most recently is the one it gets. It never
// reaches before the latest user message. The tool call currently executing
// (this recap) is never in it: its own result would be orphaned the moment it
// returns.
//
// keep and drop name calls the same way (matchCalls). A call both name is kept.
func planRecap(entries []agent.Entry, from string, keep, drop []string) (recapSpan, error) {
	var sp recapSpan
	// Search BELOW the live call. The recap call's own arguments contain `from`
	// verbatim, so a plain backward search always matches the recap itself,
	// making every span empty. Found by the first end-to-end test.
	limit := len(entries)
	if live := liveCallID(entries); live != "" {
		for i, e := range entries {
			if e.ToolCallID == live && e.Kind == agent.KindToolCall {
				limit = i
				break
			}
		}
	}
	turn := turnStart(entries[:limit])
	start := turn
	if from = strings.TrimSpace(from); from != "" {
		// The user message first. A model quoting the user's words echoes them
		// in its own turns too, so "the last entry containing it" was an echo
		// three lines back and the span collapsed to nothing. Live: it recapped
		// 1 entry of 85 characters while a 255,720-character result sat untouched.
		start = -2
		if turn >= 0 && strings.Contains(entries[turn].Content, from) {
			start = turn
		} else {
			for i := limit - 1; i > turn; i-- {
				if strings.Contains(entries[i].Content, from) {
					start = i
					break
				}
			}
		}
		if start == -2 {
			for i := turn - 1; i >= 0; i-- {
				if strings.Contains(entries[i].Content, from) {
					return sp, fmt.Errorf("%q is before the user's latest message; recap covers only the "+
						"current turn — leave out `from` to start at the user's latest message", from)
				}
			}
			return sp, fmt.Errorf("no entry contains %q — quote a phrase exactly as it appears, or leave "+
				"out `from` to start at the user's latest message", from)
		}
	}
	if start >= 0 {
		sp.Anchor = &entries[start]
	}

	live := liveCallID(entries)
	keeping, kept, unmatched := matchCalls(entries, start, live, keep)
	sp.KeptCalls, sp.Unmatched = kept.names, unmatched
	dropping, dropped, unmatchedDrop := matchCalls(entries, start, live, drop)
	sp.UnmatchedDrop = unmatchedDrop
	seen := map[string]bool{}
	for i, id := range dropped.ids {
		if !keeping[id] && !seen[id] {
			seen[id] = true
			sp.DroppedCalls = append(sp.DroppedCalls, dropped.names[i])
		}
	}
	results := map[string]agent.Entry{}
	for _, e := range entries[start+1:] {
		if e.Kind == agent.KindToolResult {
			results[e.ToolCallID] = e
		}
	}
	// live (the tool call with no result yet: this recap) is resolved above.
	for _, e := range entries[start+1:] {
		switch {
		case e.Kind == kindRecap:
			continue // a previous citation; it is not conversation
		case e.ToolCallID != "" && (keeping[e.ToolCallID] || e.ToolCallID == live):
			sp.Kept = append(sp.Kept, e)
		case e.Kind == agent.KindAssistant && hasPendingCall(entries, e):
			// The assistant turn that ISSUED the live call: dropping it would
			// leave the call with no message to belong to.
			sp.Kept = append(sp.Kept, e)
		default:
			sp.Subsumes = append(sp.Subsumes, e)
			sp.Chars += len(e.Content)
			if e.Kind == agent.KindToolResult {
				sp.Said = append(sp.Said, liftedUserWords(e.Content)...)
			}
			if midTurnUser(e) { // typed mid-turn, as its own entry (midreply.go)
				sp.Said = append(sp.Said, e.Content)
			}
			// A recap call is no work to list.
			if e.Kind == agent.KindToolCall && !dropping[e.ToolCallID] && e.ToolName != "recap" {
				if r, ok := results[e.ToolCallID]; ok {
					sp.Removed = append(sp.Removed, removedCall{Call: e, Result: r})
				}
			}
		}
	}
	if len(sp.Subsumes) == 0 {
		return sp, fmt.Errorf("nothing to recap in this turn — the span is already clean")
	}
	return sp, nil
}

// matchedCalls are the calls a term list named, in match order.
type matchedCalls struct{ ids, names []string }

// matchCalls resolves keep or drop terms to tool call ids after start.
//
// A term may be a tool_call id, a tool NAME, or a substring of the call's
// arguments — because the model cannot see call ids. They are protocol-level
// and never appear in its context, so a list keyed only on them is unusable by
// the only caller there is. Live run: the model invented "exec_2", matched
// nothing, and silently lost the one result it had asked to keep.
func matchCalls(entries []agent.Entry, start int, live string, terms []string) (map[string]bool, matchedCalls, []string) {
	ids, matched := map[string]bool{}, map[string]bool{}
	var got matchedCalls
	for _, term := range terms {
		if term == "" {
			continue
		}
		// A bare tool NAME names only that tool's MOST RECENT call. The model
		// reaches for the name it knows ("exec"), and keeping every call of it
		// preserved the 255,720-character `cat` the recap existed to remove —
		// measured, on the first run where the model recapped unprompted. A
		// phrase from the arguments is specific, so it names every match.
		byName := false
		for _, e := range entries[start+1:] {
			if e.Kind == agent.KindToolCall && e.ToolName == term && e.ToolCallID != live {
				byName = true
			}
		}
		for i := len(entries) - 1; i > start; i-- {
			e := entries[i]
			if e.Kind != agent.KindToolCall || e.ToolCallID == live {
				continue
			}
			hit := e.ToolCallID == term || strings.Contains(e.Content, term) ||
				(byName && e.ToolName == term)
			if !hit {
				continue
			}
			ids[e.ToolCallID] = true
			matched[term] = true
			got.ids, got.names = append(got.ids, e.ToolCallID), append(got.names, e.ToolName)
			if byName && e.ToolName == term && !strings.Contains(e.Content, term) {
				break // the most recent one only
			}
		}
	}
	var unmatched []string
	for _, term := range terms {
		if term != "" && !matched[term] {
			unmatched = append(unmatched, term)
		}
	}
	return ids, got, unmatched
}

// turnStart is the index of the latest user message: the current turn's start.
// -1 when there is none, so the turn is the whole session.
func turnStart(entries []agent.Entry) int {
	for i := len(entries) - 1; i >= 0; i-- {
		if turnInput(entries[i]) { // a mid-turn message is inside the turn (midreply.go)
			return i
		}
	}
	return -1
}

// liftedUserWords finds what the user typed mid-turn in a tool result: liftQueued
// appends each buffered item after a blank line, under its kind's prefix. An
// item runs to the next lifted item or to the end.
func liftedUserWords(result string) []string {
	userPrefix := queuedPolicies[queuedUser].prefix
	var out []string
	for _, item := range liftedItems(result) {
		if t, ok := strings.CutPrefix(item, userPrefix); ok {
			out = append(out, t)
		}
	}
	return out
}

// liftedItems splits the lifted tail of a result into its items, prefix and all.
func liftedItems(result string) []string {
	starts := []int{}
	for _, p := range queuedPolicies {
		for off := 0; ; {
			i := strings.Index(result[off:], "\n\n"+p.prefix)
			if i < 0 {
				break
			}
			starts = append(starts, off+i+2)
			off += i + 2
		}
		if strings.HasPrefix(result, p.prefix) {
			starts = append(starts, 0) // lifted into an empty result
		}
	}
	sort.Ints(starts)
	starts = slices.Compact(starts)
	var out []string
	for k, a := range starts {
		b := len(result)
		if k+1 < len(starts) {
			b = starts[k+1] - 2
		}
		out = append(out, result[a:b])
	}
	return out
}

// withSaid is the summary as stored: the model's account, then the user's own
// words from the span, unparaphrased and in order.
func withSaid(summary string, said []string) string {
	if len(said) == 0 {
		return summary
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(summary, "\n"))
	b.WriteString("\n\nThe user said, during this span (verbatim):")
	for i, t := range said {
		fmt.Fprintf(&b, "\n%d. %q", i+1, t)
	}
	return b.String()
}

// liveCallID is the tool call still awaiting a result: the recap call itself.
func liveCallID(entries []agent.Entry) string {
	results := map[string]bool{}
	for _, e := range entries {
		if e.Kind == agent.KindToolResult {
			results[e.ToolCallID] = true
		}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Kind == agent.KindToolCall && !results[entries[i].ToolCallID] {
			return entries[i].ToolCallID
		}
	}
	return ""
}

// hasPendingCall reports whether e is an assistant entry immediately preceding
// an unanswered tool call.
func hasPendingCall(entries []agent.Entry, e agent.Entry) bool {
	live := liveCallID(entries)
	if live == "" {
		return false
	}
	for i, x := range entries {
		if x.ToolCallID == live && x.Kind == agent.KindToolCall && i > 0 {
			return entries[i-1].ID == e.ID
		}
	}
	return false
}

// report is what the human reads AFTER the fact: what went, what stayed, what
// replaced it. Nothing here is a question — the recap has already applied — so
// it is written as an account, and it carries the replacement text in full,
// because "9 entries removed" alone is a number, not visibility.
// text is the replacement as stored: the summary, the user's words, the stubs.
func (sp recapSpan) report(text string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Removed %d entries (~%d characters) from the model's context.\n", len(sp.Subsumes), sp.Chars)
	if n := len(sp.KeptCalls); n > 0 {
		fmt.Fprintf(&b, "Kept the %s %s and its result.\n", strings.Join(sp.KeptCalls, ", "), numfmt.Noun(n, "call", "calls"))
	}
	if n := len(sp.DroppedCalls); n > 0 {
		fmt.Fprintf(&b, "Dropped the %s %s with no stub.\n", strings.Join(sp.DroppedCalls, ", "), numfmt.Noun(n, "call", "calls"))
	}
	if len(sp.Unmatched) > 0 {
		fmt.Fprintf(&b, "NOTE: %q matched nothing and was NOT kept.\n", strings.Join(sp.Unmatched, ", "))
	}
	if len(sp.UnmatchedDrop) > 0 {
		fmt.Fprintf(&b, "NOTE: drop %q matched nothing.\n", strings.Join(sp.UnmatchedDrop, ", "))
	}
	b.WriteString("\nReplaced with:\n" + indent(text))
	b.WriteString("\n\nWhat was removed is on disk; it left the model's context, not the record.")
	return b.String()
}

func indent(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = "  │ " + l
	}
	return strings.Join(lines, "\n")
}

// applyRecap rewrites the store: the span's entries move to a sidecar, one
// assistant entry takes their place, and a citation records where they went.
func (h *Harness) applyRecap(sp recapSpan, summary string) (string, error) {
	note, _, err := h.applyRecapText(sp, summary)
	return note, err
}

// applyRecapText is applyRecap, also returning the replacement text: the
// summary, the user's words, and a stub for each removed call (recapstub.go).
//
// The stubs are TEXT in the one assistant entry, not tool entries: a call and
// its result leave together or stay together, so no pair is broken.
func (h *Harness) applyRecapText(sp recapSpan, summary string) (string, string, error) {
	sidecar := h.nextRecapFile()
	if sidecar != "" {
		if err := writeSidecar(sidecar, sp.Subsumes); err != nil {
			// Refuse rather than proceed: losing the churn silently is the one
			// outcome this design exists to prevent.
			return "", "", fmt.Errorf("recap not applied — could not save what it would remove: %w", err)
		}
	}
	carried, counts := carriedStubs(sp.Subsumes)
	lines := append(carried, h.saveRemoved(sp.Removed, recapFileTag(sidecar))...)
	text := withSaid(summary, sp.Said)
	if block := stubBlockAs(lines, counts, stubHead); block != "" {
		text = strings.TrimRight(text, "\n") + "\n\n" + block
	}
	now := time.Now().UnixNano()
	replacement := agent.Entry{
		ID: uuid.New().String(), Kind: agent.KindAssistant,
		Content: text, CreatedAt: now,
	}
	citation := agent.Entry{
		ID: uuid.New().String(), Kind: kindRecap, CreatedAt: now + 1,
		Content: fmt.Sprintf("recap: %d entries (~%d chars) → %s", len(sp.Subsumes), sp.Chars, sidecarName(sidecar)),
	}
	h.store.recap(sp.Subsumes, replacement, citation)
	// The recap may have taken a once-said hint's text (forget.go). The other
	// call site is noteCompactionCause (compaction.go).
	h.forgetHints()
	// Searchable after it leaves the context (sessionindex_dund.go); a recap is
	// applied whether or not it is put.
	_ = agent.PutSpan(context.Background(), lateSessionIndex{h}, agent.SessionDocRecap,
		"recap-"+replacement.ID, "", summary, sp.Subsumes)
	h.cache.noteRecap()
	h.recapsSince.Add(1) // the next round's stat says a recap happened (roundstats.go)
	return citation.Content, text, nil
}

func sidecarName(path string) string {
	if path == "" {
		return "(in-memory session — not saved)"
	}
	return filepath.Base(path)
}

// nextRecapFile numbers the sidecars beside the session file.
func (h *Harness) nextRecapFile() string {
	base := h.cfg.SessionFile
	if base == "" {
		return ""
	}
	stem := strings.TrimSuffix(base, ".jsonl")
	for n := 1; ; n++ {
		p := fmt.Sprintf("%s.recap%d.jsonl", stem, n)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
		if n > 999 {
			return ""
		}
	}
}

func writeSidecar(path string, entries []agent.Entry) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, e := range entries {
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	return f.Sync()
}

// ── reading back what was clipped ───────────────────────────────────
//
// The cap saves the whole result to a file in the session's isolation tmp
// (isotmp.go) and the gap names its path: the same file on the host and,
// mounted at its own path, under --docker. It is read with file_read, which
// pages by byte offset (at) where there are no lines to grep. That was this
// file's read_saved tool, addressed by a ref because the host path did not
// exist inside the container (retired 2026-11-06: one tool fewer on every
// request; agentkit v0.25.0 gave file_read the paging).

// ── the tool ────────────────────────────────────────────────────────

// recap and read_saved were one tool, told apart by which fields a call
// filled. Every field was optional, so a call could fill neither shape
// ({from} alone), and a model that did so three times gave up on recap
// (USER 2026-10-27). Split, each states what it requires.

// readSavedRetired answers a call to the retired read_saved (an old
// transcript's habit, or recap given a ref): where saved output is now.
const readSavedRetired = "ERROR: read_saved is retired: saved output is a file now, and the note where a " +
	"result was clipped names its path. Read it with file_read (grep, a line range, or at for a byte page)."

func (h *Harness) runRecap(ctx context.Context, from, summary string, keep, drop []string) string {
	if strings.TrimSpace(summary) == "" {
		return "ERROR: recap needs a summary — the account that replaces what it removes."
	}
	// A tool call, so no build is on the stack; a fold elsewhere (the idle
	// suggestion's build) waits, and the span read here is what is replaced.
	h.foldMu.Lock()
	entries, err := h.store.Context(ctx, "dun")
	if err != nil {
		h.foldMu.Unlock()
		return "ERROR: could not read the conversation: " + err.Error()
	}
	sp, err := planRecap(entries, from, keep, drop)
	if err != nil {
		h.foldMu.Unlock()
		return "ERROR: " + err.Error()
	}

	// No confirmation. Recap applies and then says what it did — see the rules
	// at the top of this file.
	note, text, err := h.applyRecapText(sp, summary)
	h.foldMu.Unlock()
	if err != nil {
		return "ERROR: " + err.Error()
	}
	// The bar's context figure drops now: the removed entries' characters
	// at the measured ratio, less the text that replaced them.
	h.req.adjustCtx(h.meter.Estimate(text) - int(float64(sp.Chars)/h.meter.CharsPerToken()+0.5))
	if h.cfg.OnRecap != nil {
		h.cfg.OnRecap(RecapNote{
			Entries: len(sp.Subsumes), Chars: sp.Chars, Note: note,
			Detail: sp.report(text),
		})
	}
	// Not "Continue from here": a recap made as the task's last step read that
	// as a reason to check the work again (USER 2026-10-27 benchmark).
	since := "the user's latest message"
	if strings.TrimSpace(from) != "" {
		since = fmt.Sprintf("%q", from)
	}
	out := fmt.Sprintf("Done — %s. Everything since %s now reads as the summary you gave; "+
		"each removed call is listed under it with the path of its result. If the task is done, answer now; "+
		"otherwise continue.", note, since)
	if len(sp.Unmatched) > 0 {
		// Said plainly, because the model asked to keep something and did not
		// get it. Silence here is how it learns the wrong lesson.
		out += fmt.Sprintf("\nNOTE: %s matched no tool call in that span, so nothing was kept for it. "+
			"`keep` takes a tool NAME or a phrase from the call's arguments — call ids are not visible to you.",
			strings.Join(sp.Unmatched, ", "))
	}
	if len(sp.UnmatchedDrop) > 0 {
		out += fmt.Sprintf("\nNOTE: drop %s matched no tool call in that span, so those calls stay as stubs.",
			strings.Join(sp.UnmatchedDrop, ", "))
	}
	return out
}

// RecapNote is what the UI is told about a recap. Note is the one dim line;
// Detail is what it opens into — counts, what was kept, and the replacement
// text. Never the removed content itself: re-rendering the churn a recap just
// took out would defeat the point of it, and it is on disk for whoever wants it.
type RecapNote struct {
	Entries int
	Chars   int
	Note    string
	Detail  string
}

// ── when to suggest it ──────────────────────────────────────────────
//
// A prompt line was not enough. Measured live, with recap fully described in
// the system prompt: `cat big.log` (255,720 chars), a failed eval, two help
// lookups and two retries — 902,875 tokens billed, 65,127 active — and the
// model never called it. That is not a wording problem. The model ends its turn
// the moment it has the answer, and nothing in that moment is about its context.
//
// So the suggestion is EVENT-driven, arriving at the moment the churn is made
// rather than long afterwards, and it names the specific thing to remove.
// "Consider recapping" is advice; "the 255,720-character exec result you have
// already moved on from" is an instruction with a subject.
//
// Three triggers, in the order they are worth acting on:
//
//   1. REPETITION — the same tool several times in a row. That is flailing, and
//      the earlier attempts are superseded by definition: whatever they said,
//      the model did not accept it. This is the cheapest churn to remove and
//      the moment it is most obviously churn.
//   2. A SUPERSEDED LARGE RESULT — something big arrived and the model has
//      since done something else, which is the evidence that it has taken what
//      it needs. Nudging the moment it arrives would be telling it to discard
//      what it just asked for.
//   3. WINDOW SIZE — the fallback, for a window that got large without either
//      shape. Silent when no single entry dominates: that is compaction's
//      problem, and vague advice is exactly what already failed.

// largeResultChars is when one tool result is worth naming on its own. Roughly
// 5k tokens — enough that removing it is worth a tool call.
const largeResultChars = 20000

// repeatCalls is how many identical calls in a row read as flailing rather than
// as a plan.
const repeatCalls = 3

// repeatWorthRemoving is what that run must have COST before it is worth a tool
// call to remove. Below this the suggestion is noise — see recapCueFor.
const repeatWorthRemoving = 4000

// recapNudgeTokens is the window size that earns the fallback reminder, unless
// /context config --recap-nudge sets another (the recap-window nudge, nudges.go).
const recapNudgeTokens = 20000

// recapNudgeGrowth is how much the window must grow before saying it again.
const recapNudgeGrowth = 15000

// recapMinItem is the largest item's size under which the window-size
// reminder says nothing: there is nothing specific to point at.
const recapMinItem = 4000

// recapCue is a reason to recap, and what to say about it.
type recapCue struct {
	key    string // dedupe: the same cue is never raised twice
	detail string
	nudge  string // the registry's name: recap-repeat or recap-large
}

// recapLimits are the two shaped cues' knobs (nudges.go); a cue whose
// count is 0 is off.
type recapLimits struct {
	calls, cost int // recap-repeat
	chars       int // recap-large
}

// defaultRecapLimits are the registry's defaults.
var defaultRecapLimits = recapLimits{calls: repeatCalls, cost: repeatWorthRemoving, chars: largeResultChars}

// bigCueKey is the large-result cue's key for the result of call id. A
// whole read raises it when it lands (wholeread.go) and so claims it.
func bigCueKey(id string) string { return "big:" + id }

// maybeNudgeRecap is the window-size fallback, for churn with no shape.
func (h *Harness) maybeNudgeRecap(active int) {
	st := h.nudgeAt(nudgeRecapWindow)
	if !st.On || active < st.Knob("tokens") { // /context config --recap-nudge
		return
	}
	growth := st.Knob("growth")
	h.recapMu.Lock()
	last, lastBig := h.recapNudged, h.recapNudgedBig
	h.recapMu.Unlock()
	if last > 0 && active < last+growth {
		return
	}

	// The entries as the Shaper reads them: an old bash result it already
	// sends as a stub (bashstub.go) is not what to recap (2026-12-07,
	// i_1m99g3s3m9qw91121yv5f0 improvement 2).
	var src agent.Store = h.store
	if h.shaper != nil && h.shaper.Store != nil {
		src = h.shaper.Store
	}
	entries, err := src.Context(context.Background(), "dun")
	if err != nil || len(entries) == 0 {
		return
	}
	span := entries[turnStart(entries)+1:] // recap cannot reach before the turn
	top := largestEntries(span, 3)
	if len(top) == 0 || len(top[0].Content) < st.Knob("min_item_chars") {
		return // nothing specific to point at; that is compaction's problem
	}
	// Said again only when it is news (i_1m99g3s3m9qw91121yv5f0, 2026-12-07):
	// past ~195k tokens the growth knob is a few bash results, and the same
	// note, naming the same largest item, rode almost every tool result. A
	// new largest item is news at the growth knob; the same one only once
	// the window has grown by a quarter more.
	big := entryKey(top[0])
	if last > 0 && big == lastBig && active < last+max(growth, last/4) {
		return
	}
	h.recapMu.Lock()
	h.recapNudged, h.recapNudgedBig = active, big
	h.recapMu.Unlock()
	h.fired(nudgeRecapWindow)
	h.AsideWith(h.recapAdviceFor(windowPicture(active, top, span)), AsideOpts{Key: "recap"})
}

// windowPicture is the window note's reason: the window's size, its largest
// items this turn, and this turn's tool results by tool. One item named
// alone pointed at a 30k read while a dozen 12k bash outputs made the bulk;
// the footprint by tool says where the window actually went.
func windowPicture(active int, top, span []agent.Entry) string {
	var items []string
	for _, e := range top {
		item := numfmt.Grouped(len(e.Content)) + "-character "
		if e.ToolName != "" {
			item += e.ToolName + " "
		}
		items = append(items, item+"result")
	}
	what := fmt.Sprintf("your context is now ~%d tokens; the largest items this turn are %s", active, strings.Join(items, ", "))
	if len(top) == 1 {
		what = fmt.Sprintf("your context is now ~%d tokens; the largest item this turn is a %s", active, items[0])
	}
	type use struct{ chars, n int }
	by := map[string]*use{}
	var tools []string
	for _, e := range span {
		if e.Kind != agent.KindToolResult || e.ToolName == "" {
			continue
		}
		u := by[e.ToolName]
		if u == nil {
			u = &use{}
			by[e.ToolName] = u
			tools = append(tools, e.ToolName)
		}
		u.chars += len(e.Content)
		u.n++
	}
	if len(tools) == 0 {
		return what
	}
	sort.SliceStable(tools, func(i, j int) bool { return by[tools[i]].chars > by[tools[j]].chars })
	var parts []string
	for i, t := range tools {
		u := by[t]
		unit, results := "", "results"
		if i == 0 {
			unit = " characters"
		}
		if u.n == 1 {
			results = "result"
		}
		parts = append(parts, fmt.Sprintf("%s %s%s in %d %s", t, numfmt.Grouped(u.chars), unit, u.n, results))
	}
	return what + "; this turn's tool results by tool: " + strings.Join(parts, ", ")
}

// largestEntries is the n largest entries, largest first.
func largestEntries(entries []agent.Entry, n int) []agent.Entry {
	out := slices.Clone(entries)
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].Content) > len(out[j].Content) })
	for len(out) > 0 && len(out[len(out)-1].Content) == 0 {
		out = out[:len(out)-1]
	}
	return out[:min(n, len(out))]
}

// entryKey tells one entry from another across two reads of the window.
func entryKey(e agent.Entry) string {
	switch {
	case e.ID != "":
		return e.ID
	case e.ToolCallID != "":
		return "call:" + e.ToolCallID
	}
	return fmt.Sprintf("%s:%d", e.ToolName, len(e.Content))
}

// recapAdvice is the one wording, so every trigger says it the same way: the
// reason, then the call. No `from`: the span defaults to this turn, which is
// the commonest call and the one that cannot be misquoted.
// recapAdviceFor is recapAdvice, or (no recap tool) the same advice
// naming dunctl recap (recapctl.go).
func (h *Harness) recapAdviceFor(detail string) string {
	return recapAdvice(detail)
}

// recapAdvice is recapAdvice for a session.
func recapAdvice(detail string) string {
	return fmt.Sprintf("Context note — %s. If you no longer need it verbatim, remove it: "+
		"dunctl recap with the summary on stdin (what happened and what is true now), keeping anything "+
		"still needed with --keep \"<a phrase from the call>\". Nothing is lost; it moves "+
		"to a file and leaves your context.", detail)
}

// claimCue reports whether this suggestion has not been made before.
func (h *Harness) claimCue(key string) bool {
	h.recapMu.Lock()
	defer h.recapMu.Unlock()
	if h.recapSeen == nil {
		h.recapSeen = map[string]bool{}
	}
	if h.recapSeen[key] {
		return false
	}
	h.recapSeen[key] = true
	return true
}

// capOnce is the cap, memoized by content.
//
// It has to be applied in TWO places — once for the model (withRecapWatch) and
// once for the UI (cappedReporter) — because each tool reports its own call
// from inside its own wrapper, before the outer cap runs. Without memoizing,
// the same output would spill twice, under two refs, and the human would be
// told to read a copy the model has never heard of.
func (h *Harness) capOnce(command, out string) string {
	if len(out) <= execInlineMax {
		return out
	}
	sum := sha256.Sum256([]byte(out))
	key := hex.EncodeToString(sum[:])

	h.recapMu.Lock()
	if h.capped == nil {
		h.capped = map[string]string{}
	}
	if got, ok := h.capped[key]; ok {
		h.recapMu.Unlock()
		return got
	}
	h.recapMu.Unlock()

	capped := capExecOutputAs(out, command, h.spillExec, toolRead)

	h.recapMu.Lock()
	if h.capped == nil {
		h.capped = map[string]string{}
	}
	h.capped[key] = capped
	h.recapMu.Unlock()
	return capped
}

// keepWhole makes out its own capped form, for the model and the UI alike:
// a whole read was measured against the room left (wholeread.go), and the
// cap would clip what it was let through to read.
func (h *Harness) keepWhole(out string) {
	if len(out) <= execInlineMax {
		return
	}
	sum := sha256.Sum256([]byte(out))
	h.recapMu.Lock()
	defer h.recapMu.Unlock()
	if h.capped == nil {
		h.capped = map[string]string{}
	}
	h.capped[hex.EncodeToString(sum[:])] = out
}

// cappedReporter is the reporter a tool tells its result to, so what a
// client shows is what the MODEL saw: the call's tool_result event
// (OnToolEnd) carries the capped text, and the tool and arguments it ran
// with (ToolEnd.Ran).
//
// The -p stream used to carry the RAW result while the model got the clipped
// one: the TUI rendered a quarter-megabyte the model had never read, and anyone
// asking "why did it not see the last line?" was misled by their own screen.
// The harness has to say what actually happened.
func (h *Harness) cappedReporter() func(string, map[string]any, string) {
	if h.cfg.OnToolEnd == nil {
		return nil
	}
	return func(tool string, args map[string]any, result string) {
		shown := h.capOnce(tool+" "+oneLine(fmt.Sprint(args), 120), result)
		h.toolCur.report(tool, args, shown) // the tool_result event's text (toolevents.go)
	}
}
