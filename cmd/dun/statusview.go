package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/proto"
)

// /status for a client with no TUI (an ACP editor, the web app): the TUI's
// /status (internal/tui/splash.go statusSlash: the splash's rows, then each
// server, skill and rules file, and the spend) as one reply's text, from
// the harness. The build is this engine's: a TUI whose own build differs
// says both in its rows (Carl 2026-12-09).

// statusInfo is what the bare /status says, gathered from the harness.
type statusInfo struct {
	build, workspace         string
	provider, url, model     string
	effort, effortWords      string
	effortSent, effortReason string
	tools, toolTokens        int
	exact                    bool
	servers                  []harness.ServerState
	serverTokens             map[string]int
	skills                   []harness.Skill
	rules                    []harness.ContextPart
	window                   harness.WindowBudget
	system                   int
	spend                    *proto.Spend
}

// statusView is the bare /status's reply.
func statusView(h *harness.Harness) string {
	bd := h.SystemParts()
	in := statusInfo{build: buildinfo.Version, workspace: h.Workspace(),
		provider: engineProvider, url: engineURL, model: engineModel,
		effort: enginecmd.EffortLevel, tools: len(h.ToolNames()), exact: bd.Exact,
		servers: h.Servers(), serverTokens: map[string]int{}, skills: h.Skills(), rules: bd.Files,
		window: h.Window(), system: bd.Total, spend: spendProto(h.Spend(), time.Now())}
	if in.effort == "" {
		in.effort = harness.EffortDefault
	}
	in.effortWords = h.EffortWords(in.effort)
	in.effortSent, in.effortReason = h.EffortSent()
	if bd.Total > 0 {
		in.toolTokens = bd.Shared
		for _, p := range bd.Parts {
			if p.Name != harness.SkillsPart {
				in.toolTokens += p.Tokens
			}
			if id, ok := strings.CutPrefix(p.Name, "mcp: "); ok {
				in.serverTokens[id] = p.Tokens
			}
		}
	}
	return statusText(in)
}

// statusText renders the reply; separate from the harness for its test.
func statusText(in statusInfo) string {
	var b strings.Builder
	row := func(label, value string) { fmt.Fprintf(&b, "\n  %-12s %s", label+":", value) }
	est := "~"
	if in.exact {
		est = ""
	}

	b.WriteString("this session")
	row("build", dunconfig.FirstNonEmpty(in.build, "unknown"))
	row("workspace", dunconfig.FirstNonEmpty(in.workspace, "none"))
	model := "none yet — /model"
	if in.model != "" {
		model = in.model + " on " + dunconfig.FirstNonEmpty(in.provider, dunconfig.HostName(in.url), "?")
	} else if in.url == "" {
		model = "none yet — /login"
	}
	row("model", model)
	eff := in.effort
	if in.effortWords != "" {
		eff += " — " + in.effortWords
	}
	if in.effortSent != "" && in.effortSent != in.effort && in.effortReason != "" {
		eff += " · sent as " + in.effortSent + ": " + in.effortReason
	}
	row("effort", eff)
	tools := numfmt.Commaf("%d", in.tools)
	if in.toolTokens > 0 {
		tools += " (" + est + numfmt.TokN(in.toolTokens) + " in every request)"
	}
	row("tools", tools)
	switch {
	case in.system <= 0:
		row("context", "not measured yet")
	case in.window.Window > 0:
		row("context", fmt.Sprintf("%s%s tokens before you type, of %s (%d%%)", est, numfmt.TokN(in.system),
			numfmt.TokN(in.window.Window), in.system*100/in.window.Window))
	default:
		row("context", est+numfmt.TokN(in.system)+" tokens before you type")
	}
	switch sp := in.spend; {
	case sp == nil || sp.Calls == 0:
		row("spend", "none yet")
	case sp.Session == nil:
		row("spend", numfmt.Commaf("not reported (%d calls)", sp.Calls))
	default:
		row("spend", money(*sp.Session, sp.Currency)+numfmt.Commaf(" this session · %d of %d calls priced", sp.CostedCalls, sp.Calls))
	}

	if len(in.servers) > 0 {
		b.WriteString("\n\nservers")
		for _, st := range in.servers {
			state := "off"
			switch {
			case st.Starting:
				state = "starting"
			case st.Running:
				state = "running · " + numfmt.Commaf("%d ", st.Tools) + numfmt.Noun(st.Tools, "tool", "tools")
				if n, ok := in.serverTokens[st.ID]; ok {
					state += " · " + est + numfmt.TokN(n)
				}
			case st.Missing:
				state = "not installed"
			case st.Err != "":
				state = "did not start: " + st.Err
			}
			row(st.ID, state)
		}
	}
	if len(in.skills) > 0 {
		b.WriteString("\n\nskills")
		for _, k := range in.skills {
			v := "~" + numfmt.TokN(numfmt.EstimateTok("\n- "+k.Name+": "+k.Description))
			if k.UserOnly {
				v = "/skill only"
			}
			row(k.Name, v)
		}
	}
	if len(in.rules) > 0 {
		b.WriteString("\n\nrules")
		for _, f := range in.rules {
			row(f.Name, "~"+numfmt.TokN(f.Tokens))
		}
	}
	b.WriteString("\n\nmore: /model · /effort · /mcp info · /context · /usage")
	return b.String()
}
