package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"sort"
	"strings"

	"github.com/iodesystems/agentkit/agent"
)

// Clipping — shrink an oversized entry the fold would keep verbatim.
//
// A fold keeps the newest entries whole (the pristine tail, and FoldKeepPct's
// band), and LOD stubs only what is older than the tail; agentkit's
// MaxToolResultChars bounds a tail RESULT at 64k chars, and nothing bounds a
// tail CALL's arguments or an assistant's text. Terminal-Bench, 2026-12-07
// (write-compressor, aw4 i_1m93t2q2g1kd5dwvqrav6b ask 3): the kept tail held
// single entries of 35k-96k chars — a bash heredoc writing a whole C file, a
// write call with 55k of content, a `dunctl recap` whose stdin was 90k, a 90k
// bash result, assistant messages of 55-96k. Four entries were 102k of a 96k
// budget; every fold summarized the 2 entries before them, freed nothing,
// and ran again the next round ("history 112.8k → 112.7k").
//
// So, on the Shaper's Rehead hook (once per build, only when the prompt is
// still over target after LOD, just before a fold, or at a sticky LOD
// boundary move that stubs alone cannot finish: rehead.go), every entry over
// clipShare of the budget is cut to its head and tail, and the whole text is
// saved to a file the stub names (saveBoth: the isolation tmp, readable by
// path). The newest round stays whole: it is what the model is about to act
// on. Unless that round alone is over the budget: then no fold can make room
// beside it, and it is clipped too. The rewrite breaks the prompt cache from
// the first clipped entry; the fold it replaces or precedes breaks it anyway.
// User entries and fold summaries are never clipped.

// clipShare: an entry over BudgetTokens/clipShare is clipped. The pristine
// tail is 6 messages and 4 tool entries; at a twelfth each, ten of them are
// at most 83% of the budget, so the tail alone cannot keep a fold from
// landing under it. Below this an entry is left to LOD and the fold.
const clipShare = 12

// clipHead and clipTail are how much of a clipped text stays: about LOD's
// 4000-char stub, the head larger (a file's top, a command's first lines),
// the tail for an exec's verdict and an answer's conclusion.
const (
	clipHead = 1500
	clipTail = 500
)

// clipArgMax is the longest string argument a clipped call keeps whole; a
// longer one keeps its first clipArgHead chars.
const (
	clipArgMax  = 1000
	clipArgHead = 600
)

// clipMark opens the note inside a clipped text; a text that holds it is
// not clipped again.
const clipMark = "[dun: "

// clipOversized clips the oversized entries in the store and reports how
// many it changed. budget is the Shaper's BudgetTokens.
func (h *Harness) clipOversized(ctx context.Context, sessionID string, budget int, est agent.TokenEstimator) int {
	if budget <= 0 || est == nil {
		return 0
	}
	entries, err := h.store.Context(ctx, sessionID)
	if err != nil {
		return 0
	}
	limit := budget / clipShare
	start := newestRound(entries)
	round := 0
	for _, e := range entries[start:] {
		round += est.Estimate(e.Content)
	}
	repl := map[string]string{}
	saved, dir := 0, ""
	for i, e := range entries {
		if i >= start && round <= budget {
			break
		}
		if !clippable(e) || est.Estimate(e.Content) <= limit {
			continue
		}
		path := h.saveBoth("clip-"+filepath.Base(e.ID)+".txt", []byte(e.Content))
		if path == "" {
			continue // nothing is cut that is not saved first
		}
		c := clipEntry(e, path)
		if len(c) >= len(e.Content) {
			continue
		}
		repl[e.ID] = c
		saved += len(e.Content) - len(c)
		dir = filepath.Dir(path)
	}
	n := h.store.replaceContents(repl)
	if n > 0 {
		h.cache.noteRehead(n, saved)
		log.Printf("dun: clipped %d oversized entries (over %d tokens, 1/%d of the %d budget; %d chars) before the fold; whole texts in %s",
			n, limit, clipShare, budget, saved, dir)
	}
	return n
}

// clippable: a call, a result or an assistant message not clipped already.
func clippable(e agent.Entry) bool {
	switch e.Kind {
	case agent.KindToolCall, agent.KindToolResult, agent.KindAssistant:
	default:
		return false
	}
	return !strings.Contains(e.Content, clipMark) && !strings.HasPrefix(e.Content, reheadStubPrefix)
}

// newestRound is the index where the newest round starts: the last run of
// assistant entries and calls, and the results and notices after it. A
// history that ends on a user entry has no round after it: len(entries).
func newestRound(entries []agent.Entry) int {
	i := len(entries) - 1
	for i >= 0 && !roundOpener(entries[i].Kind) {
		i--
	}
	if i >= 0 && entries[i].Kind == agent.KindUser {
		return len(entries)
	}
	for i >= 0 && roundOpener(entries[i].Kind) && entries[i].Kind != agent.KindUser {
		i--
	}
	return i + 1
}

func roundOpener(k agent.EntryKind) bool {
	return k == agent.KindAssistant || k == agent.KindToolCall || k == agent.KindUser
}

// clipEntry is e's content clipped; path holds the whole of it.
func clipEntry(e agent.Entry, path string) string {
	if e.Kind == agent.KindToolCall {
		if c, ok := clipArgs(e, path); ok {
			return c
		}
	}
	what := "message"
	if e.Kind == agent.KindToolResult {
		what = "result"
	}
	return clipText(e.Content, fmt.Sprintf("%s%d characters were cut from the middle of this %s to keep the context under budget; the whole text is in %s]",
		clipMark, len(e.Content)-clipHead-clipTail, what, path))
}

// clipText is s's head, the note, and its tail.
func clipText(s, note string) string {
	if len(s) <= clipHead+clipTail+len(note) {
		return s
	}
	return validCut(s[:clipHead]) + "\n…" + note + "…\n" + validCut(s[len(s)-clipTail:])
}

// clipArgs clips each long string argument of a call, keeping the arguments
// valid JSON: they are sent back as the call's arguments. A write's content
// is already in its file; anything else is in path. ok is false when the
// arguments are not a JSON object.
func clipArgs(e agent.Entry, path string) (string, bool) {
	var args map[string]any
	if json.Unmarshal([]byte(e.Content), &args) != nil || args == nil {
		return "", false
	}
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	changed := false
	for _, k := range keys {
		s, ok := args[k].(string)
		if !ok || len(s) <= clipArgMax {
			continue
		}
		where := "the whole call is in " + path
		if p, _ := args["path"].(string); p != "" && k == "content" {
			where = "it was written to " + p + " (read it there; it may have changed since), and the whole call is in " + path
		}
		args[k] = validCut(s[:clipArgHead]) + fmt.Sprintf("\n…%s%d more characters of this argument were cut from context after the call ran; %s]",
			clipMark, len(s)-clipArgHead, where)
		changed = true
	}
	if !changed {
		return "", false
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // a heredoc's < and > stay as the model wrote them
	if enc.Encode(args) != nil {
		return "", false
	}
	return strings.TrimSuffix(b.String(), "\n"), true
}

// validCut drops the split rune a byte cut can leave: invalid UTF-8, which
// some providers refuse.
func validCut(s string) string { return strings.ToValidUTF8(s, "") }
