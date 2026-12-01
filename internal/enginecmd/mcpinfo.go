package enginecmd

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/textfmt"
)

// /mcp info: every server — what it is doing, its mode, its tools and what
// they cost in every request — then the total and its share of the window,
// and for each direct server heavy enough, the command that makes it
// scripted with what that saves. The engine says it (control "mcpinfo"), so every client gets
// the same rows; they are plain and the conversation wraps them, so a narrow
// screen breaks a row between words and never cuts one.
//
// The numbers are the context breakdown's (context_tokens.go): a server's
// "mcp: <id>" part is MARGINAL — what leaving its schemas out saves — which
// is the question a savings hint answers. A scripted server has no part: its
// schemas are not in the request (bash reaches it through mcpx).

// McpInfoIn is what /mcp info reads.
type McpInfoIn struct {
	Servers []harness.ServerState
	Parts   []harness.ContextPart // the context's parts; a server's is "mcp: <id>"
	Counted bool                  // the parts are in: the first count lands after the start
	Exact   bool                  // the parts were counted, not estimated
	Window  int                   // the model's window; 0 unknown
	// What the schemas cost over the stats ledger's recent rounds, and the
	// endpoint's measured prefill speed (dun/roundstats.go); zero when
	// nothing has been recorded or measured.
	Usage       harness.StatsSummary
	UsageDays   int
	Speed       float64
	SpeedRounds int
}

// McpInfo is /mcp info's rows.
func McpInfo(in McpInfoIn) string {
	est := "~"
	if in.Exact {
		est = ""
	}
	cost, total := map[string]int{}, 0
	for _, p := range in.Parts {
		if id, ok := strings.CutPrefix(p.Name, "mcp: "); ok {
			cost[id] = p.Tokens
			total += p.Tokens
		}
	}
	idW := 0
	for _, st := range in.Servers {
		idW = max(idW, len(st.ID))
	}
	rows := []string{"mcp servers"}
	for _, st := range in.Servers {
		f := []string{infoState(st), infoMode(st)}
		if st.Running && st.Tools > 0 {
			f = append(f, fact(textfmt.Plural(st.Tools, "tool")))
		}
		switch {
		case !in.Counted || !st.Running:
		case st.LeanMode == mcpserver.LeanScripted && !mcpserver.IsBuiltin(st.ID):
			// no schemas in the request: its prompt line, and what direct would add
			f = append(f, fact("~"+numfmt.TokN(st.Cost)+" tokens per request")+" (direct would add "+fact("~"+numfmt.TokN(st.DirectCost))+")")
		default:
			f = append(f, fact(est+numfmt.TokN(cost[st.ID])+" tokens"))
		}
		if st.Running && st.Setup != nil {
			if n := len(st.Setup.MissingLSPs()); n > 0 {
				f = append(f, fact(textfmt.Plural(n, "language server")+" missing")) // /lsp lists them
			}
			if st.Setup.CapabilityOff(harness.CapSemantic) {
				f = append(f, fact("semantic search off")) // /rag says why, /rag setup turns it on
			}
		}
		rows = append(rows, "  "+textfmt.Pad(st.ID, idW)+"  "+strings.Join(f, " · "))
	}
	if len(in.Servers) == 0 {
		rows = append(rows, "  none yet — /mcp add")
	}
	switch {
	case !in.Counted:
		rows = append(rows, "  tokens: counting…")
	case in.Window > 0:
		pct := int(math.Round(float64(total) * 100 / float64(in.Window)))
		rows = append(rows, "  total "+fact(est+numfmt.TokN(total)+" tokens")+" in every request, "+fact(fmt.Sprintf("%d%% of the %s window", pct, numfmt.TokK(in.Window))))
	default:
		rows = append(rows, "  total "+fact(est+numfmt.TokN(total)+" tokens")+" in every request")
	}
	if in.Counted {
		rows = append(rows, costRows(in, cost)...)
	}
	if hints := scriptHints(in, cost); len(hints) > 0 {
		rows = append(rows, "to save tokens:")
		rows = append(rows, hints...)
	}
	return strings.Join(append(rows, "/mcp help for more"), "\n")
}

// scriptHints are the direct servers worth making scripted, one row each,
// with what it saves: the server's marginal part.
//
// The mark is harness.HeavyServerTokens (5000), the one /mcp tools draws its
// "heavy" hint at, so the two never disagree about which server is heavy.
func scriptHints(in McpInfoIn, cost map[string]int) []string {
	if !in.Counted {
		return nil
	}
	var out []string
	for _, st := range in.Servers {
		n := cost[st.ID]
		if mcpserver.IsBuiltin(st.ID) || st.LeanMode != mcpserver.LeanDirect || !st.Running || n < harness.HeavyServerTokens {
			continue
		}
		out = append(out, "  "+fact("/mcp mode "+st.ID+" scripted")+" — saves "+fact("~"+numfmt.TokN(n)+" tokens"))
	}
	return out
}

// infoState is what a server is doing, in the splash's words: running,
// starting (for how long), did not start (and why), or off.
func infoState(st harness.ServerState) string {
	switch {
	case st.Starting:
		if st.StartingSeconds > 0 {
			return fact(fmt.Sprintf("starting %ds", int(st.StartingSeconds)))
		}
		return "starting…"
	case st.Err != "":
		return fact("did not start:") + " " + textfmt.OneLine(st.Err)
	case st.Running:
		return "running"
	}
	return "off"
}

// fact keeps a fact's words on one row: the conversation wraps at a space,
// and a no-break space is not one ("~1.1k" over "tokens" read as two facts).
func fact(s string) string { return strings.ReplaceAll(s, " ", "\u00a0") }

// infoMode is a server's mode: scripted, direct, or built-in (which has no
// choice).
func infoMode(st harness.ServerState) string {
	if st.Via == "" {
		return "built-in"
	}
	if st.LeanMode == mcpserver.LeanDirect {
		return mcpserver.LeanDirect
	}
	return mcpserver.LeanScripted
}

// McpHelp is /mcp help: the actions, one line each, from the command's own
// spec — the palette's and /help mcp's words.
func McpHelp() string {
	for _, c := range OwnCommands("") {
		if c.Name != "mcp" {
			continue
		}
		w := 0
		for _, ch := range c.Choices {
			w = max(w, len(ch.Value))
		}
		rows := []string{"/mcp alone: a table of every server, on or off, and where that is set"}
		for _, ch := range c.Choices {
			rows = append(rows, "  "+textfmt.Pad(ch.Value, w)+"  "+ch.Description)
		}
		return strings.Join(rows, "\n")
	}
	return ""
}

// ServerActions are the actions /mcp passes to its servers (servers.go,
// runServerCmd); the others it handles itself.
var ServerActions = map[string]bool{"on": true, "off": true, "unset": true, "restart": true, "auto": true, "manual": true}

// UnknownMCPAction is the one answer to /mcp <a> when a is no action: the
// nearest action when one is a typo away, and where the list is.
func UnknownMCPAction(a string) string {
	best, bestD := "", 3 // a typo: at most two edits
	for _, c := range OwnCommands("") {
		if c.Name != "mcp" {
			continue
		}
		for _, ch := range c.Choices {
			if d := editDistance(a, ch.Value); d < bestD {
				best, bestD = ch.Value, d
			}
		}
	}
	msg := "unknown /mcp action " + strconv.Quote(a)
	if best != "" {
		msg += " — did you mean /mcp " + best + "?"
	}
	return msg + " /mcp help lists them"
}

// editDistance is the Levenshtein distance between a and b.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// costRows say what each server's schemas cost over the recorded rounds, in
// tokens, time and money (USER 2026-10-24: an
// excessive server is an anti-pattern; scripting keeps its tools without
// paying for the ones a turn does not need). Only the rounds that processed
// the prefix count: a cached prefix is nearly free to reuse, so counting
// every request would overstate it. The worst case, every request
// uncached, is the last row, at the measured speed.
func costRows(in McpInfoIn, cost map[string]int) []string {
	u := in.Usage
	var rows []string
	price := 0.0
	if u.CostTokens > 0 {
		price = u.Cost / float64(u.CostTokens)
	}
	spent := func(tok int) string {
		var out []string
		if in.Speed > 0 {
			out = append(out, fact("~"+numfmt.Secs(float64(tok)/in.Speed*1000)))
		}
		if price > 0 {
			out = append(out, fact("~"+numfmt.TurnMoney(float64(tok)*price, u.Currency)))
		}
		if len(out) == 0 {
			return ""
		}
		return " · " + strings.Join(out, " · ")
	}
	for _, st := range in.Servers {
		su := u.Servers[st.ID]
		switch {
		case cost[st.ID] > 0 && su != nil && su.Processed > 0:
			rows = append(rows, "  "+st.ID+": its "+fact("~"+numfmt.TokN(cost[st.ID]))+" of schemas, processed in "+fact(textfmt.Plural(su.Processed, "request"))+": "+
				fact("~"+numfmt.TokN(su.Tokens)+" tokens")+spent(su.Tokens))
		}
	}
	if len(rows) > 0 {
		hit := ""
		if u.Prompt > 0 {
			hit = fmt.Sprintf("; the cache reused %d%% of all prompt tokens", u.Cached*100/u.Prompt)
		}
		head := fmt.Sprintf("what the schemas cost, last %d days (%s, %s processed the prefix, the rest reused it from the cache%s):",
			in.UsageDays, textfmt.Plural(u.Rounds, "request"), fact(fmt.Sprintf("%d", u.Processed)), hit)
		rows = append([]string{head}, rows...)
	}
	total := 0
	for _, n := range cost {
		total += n
	}
	switch {
	case in.Speed > 0 && total > 0:
		rows = append(rows, "an uncached request processes all "+fact("~"+numfmt.TokN(total)+" tokens")+" of tool schemas: "+
			fact("~"+numfmt.Secs(float64(total)/in.Speed*1000))+" at "+fact(numfmt.Rate(in.Speed))+" (measured over "+textfmt.Plural(in.SpeedRounds, "request")+")")
	case in.Speed == 0 && u.Rounds > 0:
		rows = append(rows, "prefill speed: not measured — the endpoint reports no timings (llama.cpp does)")
	}
	return rows
}
