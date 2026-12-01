package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/mcptable"
	"github.com/iodesystems/dun/internal/textfmt"
)

// The server switches as commands and as a table (dun mcpscope.go has the
// model): on/off at global, project or session scope, unset at the last two,
// and the mode at each — scripted (reached through mcpx only; "shell" in the
// files, as older dun wrote it) or direct (its tools also in the model's list).
//
//	/mcp on|off <id> [--global|--project|--session]   bare: this session
//	/mcp unset <id> --project|--session
//	/mcp mode <id> direct|scripted|unset [--scope]
//	                                   via and move are synonyms; standalone
//	                                   is direct, shell is scripted
//	/mcp instance <id> shared|session|agent|unset [--scope]
//	/mcp toggle <id> <tool> on|off|unset [--scope]

// scopeArg reads the scope flags after a command; def when there are none.
func scopeArg(flags []string, def string) (string, error) {
	scope := ""
	for _, f := range flags {
		s, ok := mcpserver.ParseScope(f)
		if !ok || !strings.HasPrefix(f, "-") {
			return "", fmt.Errorf("%q: want --global, --project or --session", f)
		}
		if scope != "" && scope != s {
			return "", fmt.Errorf("one scope at a time")
		}
		scope = s
	}
	if scope == "" {
		scope = def
	}
	return scope, nil
}

// runSwitchCmd sets one server's on/off switch: verb on, off or unset.
func runSwitchCmd(ctx context.Context, h *harness.Harness, alias, verb string, flags []string) string {
	id, label := alias, alias
	def := mcpserver.ScopeSession
	if verb == "unset" {
		def = ""
	}
	scope, err := scopeArg(flags, def)
	if err != nil {
		return label + ": " + err.Error()
	}
	var on *bool
	switch verb {
	case "on", "off":
		b := verb == "on"
		on = &b
	case "unset":
		if scope == "" || scope == mcpserver.ScopeGlobal {
			return "usage: /mcp unset <id> --project|--session (the global switch is on or off)"
		}
	default:
		return "unknown switch " + verb + " — on, off or unset"
	}
	t0 := time.Now()
	path, err := h.SetServerOn(ctx, id, scope, on)
	st, _ := stateOf(h, id)
	registerMsg := ""
	if verb == "on" {
		registerMsg = h.RegisterDocsServer(ctx, id)
	}
	if path == "" && err != nil {
		return label + ": " + textfmt.OneLine(err.Error())
	}
	msg := label + ": " + scope + " " + verb
	if path != "" {
		msg += " (saved to " + path + ")"
	}
	msg += " → " + mcptable.StateCell(st) + " · " + mcptable.ServerDetail(st)
	if elapsed := time.Since(t0); elapsed > time.Second {
		msg += fmt.Sprintf(" · %s", elapsed.Round(time.Second))
	}
	if err != nil {
		msg += "\ndid not start — " + textfmt.OneLine(err.Error()) + "\ncarrying on without it; fix and /mcp on " + id + " again"
	}
	// Said, because the switch the user just set is not the one that decides.
	if st.From != scope && st.From != "" {
		msg += "\nthe " + fromWord(st.From) + " switch decides here"
	}
	if verb == "unset" && scope == mcpserver.ScopeProject && st.Project != "" {
		msg += "\nthe repo's dun.json sets it for this project — that is the project value while the project's state is unset"
	}
	if registerMsg != "" {
		msg += "\n" + registerMsg
	}
	return msg + ingestLine(h, id)
}

// runViaCmd sets a server's mode: mode <id> standalone|scripted|unset [--scope].
func runViaCmd(ctx context.Context, h *harness.Harness, f []string) string {
	const usage = "usage: /mcp mode <id> direct|scripted|unset [--global|--project|--session] (bare: this session)"
	if len(f) < 2 {
		return usage
	}
	id, via := f[0], strings.ToLower(f[1])
	scope, err := scopeArg(f[2:], mcpserver.ScopeSession)
	if err != nil {
		return "mcp mode: " + err.Error()
	}
	before, _ := stateOf(h, id)
	return runLeanModeCmd(ctx, h, id, via, scope, before)
}

// runLeanModeCmd is /mcp mode in a lean session: scripted (reached
// through mcpx only) or direct (its tools also in the model's list),
// stored in the via switch at scope, and answered with the effect.
func runLeanModeCmd(ctx context.Context, h *harness.Harness, id, word, scope string, before harness.ServerState) string {
	const usage = "usage: /mcp mode <id> direct|scripted|unset [--global|--project|--session] (bare: this session)"
	var via string
	switch word {
	case "unset":
	case mcpserver.ViaDirect, mcpserver.ModeStandalone:
		via = mcpserver.ViaDirect
	case mcpserver.ViaScripted, mcpserver.ModeScripted:
		via = mcpserver.ViaScripted
	default:
		return usage
	}
	if _, err := h.SetServerVia(ctx, id, scope, via); err != nil {
		return "mcp mode: " + err.Error()
	}
	st, _ := stateOf(h, id)
	return leanModeReply(before, st, scope, via)
}

// leanModeReply is what a lean mode change did: the mode, and what it
// does to the model's tool list and the prompt cache.
func leanModeReply(before, st harness.ServerState, scope, via string) string {
	set := "unset at " + scope
	if via != "" {
		set = "set " + map[string]string{mcpserver.ViaDirect: mcpserver.LeanDirect, mcpserver.ViaScripted: mcpserver.LeanScripted}[via] + " at " + scope
	}
	if before.LeanMode == st.LeanMode {
		return st.ID + ": mode unchanged (" + mcptable.ViaCell(st) + ") — " + set + "; the tool list and the prompt cache are as they were"
	}
	tools := "its tools"
	if st.Tools > 0 {
		tools = "its " + textfmt.Plural(st.Tools, "tool")
	}
	var effect string
	switch {
	case st.LeanMode == mcpserver.LeanDirect && !st.Auto:
		effect = tools + " join the model's list when it is on; prompt cache resets then"
	case st.LeanMode == mcpserver.LeanDirect:
		effect = tools + " join the model's list next turn; prompt cache resets"
	case !st.Auto:
		effect = "off: nothing in the model's list changes"
	default:
		effect = tools + " leave the model's list next turn (bash still reaches them: dunctl mcp " + st.ID + "); prompt cache resets"
	}
	return st.ID + ": " + st.LeanMode + " (" + set + ") — " + effect
}

// runInstanceCmd sets a server's instance: instance <id>
// shared|session|agent|unset [--scope].
func runInstanceCmd(ctx context.Context, h *harness.Harness, f []string) string {
	const usage = "usage: /mcp instance <id> shared|session|agent|unset [--global|--project|--session] (bare: this session)"
	if len(f) < 2 {
		return usage
	}
	id, inst := f[0], strings.ToLower(f[1])
	scope, err := scopeArg(f[2:], mcpserver.ScopeSession)
	if err != nil {
		return "mcp instance: " + err.Error()
	}
	if inst == "unset" {
		inst = ""
	} else if v, err := mcpserver.NormalizeInstance(inst); err != nil {
		return usage
	} else if v == "" {
		inst = mcpserver.InstanceShared
	}
	if _, err := h.SetServerInstance(ctx, id, scope, inst); err != nil {
		return "mcp instance: " + err.Error()
	}
	st, _ := stateOf(h, id)
	word := inst
	if word == "" {
		word = "unset"
	}
	msg := id + ": instance " + scope + " " + word + " → " + mcptable.InstanceCell(st) + " · " + mcptable.ServerDetail(st)
	if st.InstanceFrom != scope && st.InstanceFrom != "" && inst != "" {
		msg += "\nthe " + fromWord(st.InstanceFrom) + " switch decides here"
	}
	return msg
}

// toolSwitchLine sets one tool's switch and says what happened.
func toolSwitchLine(h *harness.Harness, id, tool, verb string, flags []string) string {
	scope, err := scopeArg(flags, mcpserver.ScopeSession)
	if err != nil {
		return id + ": " + err.Error()
	}
	var on *bool
	switch verb {
	case "on", "off":
		b := verb == "on"
		on = &b
	case "unset":
	default:
		return "usage: /mcp toggle <id> <tool> on|off|unset [--global|--project|--session]"
	}
	path, changed, err := h.SetToolOn(id, tool, scope, on)
	switch {
	case err != nil:
		return id + ": " + err.Error()
	case !changed:
		return id + ": " + tool + " is already " + verb + " at " + scope + " scope"
	}
	msg := id + ": " + tool + " " + verb + " at " + scope + " scope"
	if path != "" {
		msg += " (saved to " + path + ")"
	}
	return msg + "; the model sees it from the next turn"
}

// fromWord names a deciding scope.
func fromWord(from string) string {
	if from == "flag" {
		return "--rag/--lsp flag (this run)"
	}
	return from
}
