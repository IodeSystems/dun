package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// The slash commands the ENGINE carries out, as data (proto.Commands) and as
// one router (routeSlash). A client that is not the TUI — the web app, the
// phone — gets the list from the commands event and sends a typed line as
// control "slash"; the TUI keeps its own table for the commands only it can
// run (mouse, trace, forms, pickers), and a test pins its engine-routed
// entries to this list.

// commandsEvent is the list, with the current state of each toggle.
func commandsEvent(h *harness.Harness) *proto.Commands {
	exts, _ := engineExtensions(h.Extensions())
	return enginecmd.CommandList(h.Servers(), isolationMode(h), exts...)
}

// providersMu orders provider changes and model listings in the engine, so
// the last models event a client gets reflects the last change: a listing
// started just before an edit cannot land after it with the old key.
var providersMu sync.Mutex

// modelsEvent lists every saved provider's models, fetched in parallel.
// Keys stay here; a client gets names, URLs and ids.
func modelsEvent() *proto.Models {
	cfg := dunconfig.LoadConfig()
	ps, def := cfg.ProviderList(), cfg.ActiveName()
	out := make([]proto.ModelProvider, len(ps))
	var wg sync.WaitGroup
	for i, p := range ps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids, why := dunconfig.ListModels(p.URL, p.Key)
			if ids == nil {
				ids = []string{} // a list, never null, for every client
			}
			mk := datapolicy.MarksOf(p, ids) // a gateway's or an owner's per-model zdr false; the blessings
			out[i] = proto.ModelProvider{Name: p.Name, URL: p.URL, IDs: ids, Error: why,
				Default: p.Name == def, Key: p.Key != "", Data: datapolicy.Can(p), NoZDR: mk.NoZDR, NoZDRIDs: mk.NoZDRIDs,
				Blessed: mk.Blessed, BlessedIDs: mk.BlessedIDs, DataNote: datapolicy.Why(p)}
		}()
	}
	wg.Wait()
	return &proto.Models{Providers: out}
}

// scopeFlag is a scope as typed ("" none).
func scopeFlag(scope string) string {
	if scope == "" {
		return ""
	}
	return "--" + scope
}

func lowerAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToLower(s)
	}
	return out
}

// isJobID says s is a job number ("3" or "#3").
func isJobID(s string) bool {
	n, err := strconv.Atoi(strings.TrimPrefix(s, "#"))
	return err == nil && n > 0
}

// jobsCmd carries out /jobs for every client: action "" lists the running
// jobs, "kill <n>" and "kill all" end them, "clear" drops the finished ones. The answer is the message shown.
func jobsCmd(h *harness.Harness, action string) string {
	f := strings.Fields(action)
	if len(f) == 0 {
		return jobsListing(h.RunningJobs(), time.Now())
	}
	if len(f) == 1 && f[0] == "clear" {
		n, a := h.ClearDoneJobs(), h.ClearDoneAgents()
		return fmt.Sprintf("cleared %d finished job(s) and %d stopped or dismissed agent(s); logs and transcripts kept", n, a)
	}
	if len(f) == 2 && f[0] == "kill" {
		if f[1] == "all" {
			return h.KillAllJobs("user")
		}
		if n, err := strconv.Atoi(f[1]); err == nil {
			msg, err := h.KillJob(n, "user")
			if err != nil {
				return err.Error()
			}
			return msg
		}
	}
	return "usage: /jobs [kill <n>|kill all|clear]"
}

// artifactCmd carries out /artifact for every client: "chat <file>
// [message...]" starts an artifact chat with file as an artifact — a
// sub-agent owned by this session, bound to the file (harness
// StartArtifactChat). The answer names the child session id,
// <parent>.<n>, so the chat is seen as owned through the parent.
func artifactCmd(h *harness.Harness, action string) string {
	file, message, err := parseArtifactChat(action)
	if err != nil {
		return err.Error()
	}
	chat, err := h.StartArtifactChat(file, message)
	if err != nil {
		return err.Error()
	}
	if chat.Queued {
		return "Artifact chat queued on " + chat.File + " (owned by " + chat.Parent + "): no sub-agent slot is free, so it starts when one finishes; its start arrives as a notice."
	}
	if chat.Message == "" {
		return "Started artifact chat " + chat.Session + " on " + chat.File + " (owned by " + chat.Parent + ")."
	}
	return "Started artifact chat " + chat.Session + " on " + chat.File + " (owned by " + chat.Parent + "): " + chat.Message
}

// parseArtifactChat splits an /artifact action: "chat <file> [message...]".
// The file keeps its case; the message is the rest of the line as typed.
func parseArtifactChat(action string) (file, message string, err error) {
	verb, rest, _ := strings.Cut(strings.TrimSpace(action), " ")
	if verb != "chat" {
		return "", "", fmt.Errorf("usage: /artifact chat <file> [message...]")
	}
	if file, message, _ = strings.Cut(strings.TrimSpace(rest), " "); file == "" {
		return "", "", fmt.Errorf("usage: /artifact chat <file> [message...]")
	}
	return file, strings.TrimSpace(message), nil
}

// jobsListing is bare /jobs: one line per running job — id, command, age,
// and its last line of output.
func jobsListing(jobs []harness.JobInfo, now time.Time) string {
	if len(jobs) == 0 {
		return "no background jobs are running"
	}
	lines := []string{fmt.Sprintf("%d running (/jobs kill <n> to stop one):", len(jobs))}
	for _, j := range jobs {
		line := "  " + harness.JobLine(j, now)
		if j.Last != "" {
			line += " ⟩ " + harness.ShortCommand(j.Last, 80)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// slashRoutes are what routeSlash needs from the engine.
type slashRoutes struct {
	server  func(alias, action string)
	control func(id, action string)
	reset   func(clearChoice) // /clear, with what becomes of the jobs and the plan
	reply   func(msg string)  // an answer that is not a command's own event
	// exts are the extensions whose slash commands route (engineExtensions);
	// nil is the bundled ones.
	exts []mcpserver.Extension
}

// routeSlash carries out one slash line ("raglit on", "/remember the tests are
// slow") from a client that is not the TUI.
func routeSlash(line string, r slashRoutes) {
	f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "/"))
	if len(f) == 0 {
		r.reply("an empty command")
		return
	}
	name, args := strings.ToLower(f[0]), f[1:]
	if name == "poly-lsp" { // its name until /lsp (2026-10-29)
		name = "lsp"
	}
	arg := func(i int) string {
		if i < len(args) {
			return strings.ToLower(args[i])
		}
		return ""
	}
	// /rag projects: dund's project sets and their settings (ragprojects.go).
	if name == "rag" && arg(0) == "projects" {
		r.control("ragprojects", strings.Join(args[1:], " "))
		return
	}
	exts := r.exts
	if exts == nil {
		exts = mcpserver.BundledExtensions()
	}
	for _, e := range exts {
		if e.SlashName() != name {
			continue
		}
		// /<slash> <command> <text> calls the extension's tool, the text as
		// typed; anything else is its server's switch.
		if _, ok := e.Slash.Commands[arg(0)]; ok && len(args) > 0 {
			r.control("ext", "call "+e.ID+" "+arg(0)+" "+strings.Join(args[1:], " "))
			return
		}
		// watch|attach|detach, by the extension's roles: a directory and an
		// index name keep their case.
		if enginecmd.ExtIndexVerb(e, arg(0)) {
			r.control("ext", strings.TrimSpace(arg(0)+" "+e.ID+" "+strings.Join(args[1:], " ")))
			return
		}
		// exclude|include <dir>: the directory keeps its case.
		if enginecmd.ExcludeVerb(e.ID, arg(0)) {
			r.server(e.ID, strings.TrimSpace(arg(0)+" "+strings.Join(args[1:], " ")))
			return
		}
		// /lsp add|remove: a command line for poly-lsp-mcp, its case kept.
		if e.ID == mcpserver.ServerCode && (arg(0) == "add" || arg(0) == "remove") {
			r.server(e.ID, arg(0)+" "+strings.Join(args[1:], " "))
			return
		}
		r.server(e.ID, strings.Join(lowerAll(args), " "))
		return
	}
	switch name {
	case "mcpx":
		// The rest of the line as typed: a tool's values keep their case
		// and quotes (mcpxslash.go).
		_, rest := textfmt.CutFields(strings.TrimPrefix(strings.TrimSpace(line), "/"), 1)
		r.control("mcpx", rest)
	case "acp":
		if len(args) > 0 {
			r.reply("usage: /acp — what the ACP editor offered this session and what dun does with each offer")
			return
		}
		r.control(name, "")
	case "ext":
		if len(args) > 1 || (len(args) == 1 && arg(0) != "info") {
			r.reply("usage: /ext [info] — lists the extensions")
			return
		}
		r.control(name, "")
	case "mcp":
		// enable and disable are on and off (mcpedit.go: the words dun mcp
		// takes from a shell).
		if a := arg(0); a == "enable" || a == "disable" {
			args = append([]string{map[string]string{"enable": "on", "disable": "off"}[a]}, args[1:]...)
		}
		switch arg(0) {
		case "add":
			if len(args) < 3 {
				r.reply("usage: /mcp " + mcpAddUsage + " — or /mcp add alone in the TUI for the form")
				return
			}
			e, err := parseMCPEdit("add", args[1:])
			if err == nil && e.Session != "" {
				err = fmt.Errorf("--session here is this session: no =<id>")
			}
			if err != nil {
				r.reply("mcp add: " + err.Error())
				return
			}
			b, _ := json.Marshal(e.Spec)
			scope := e.Scope
			if scope == "" {
				scope = mcpserver.ScopeGlobal
			}
			r.control("mcp", "add --"+scope+" "+string(b))
		case "map", "unmap":
			// An editor server's name keeps its case (/acp lists them);
			// the scope flag is lower-cased.
			rest := make([]string, len(args)-1)
			for i, a := range args[1:] {
				if strings.HasPrefix(a, "-") {
					a = strings.ToLower(a)
				}
				rest[i] = a
			}
			r.control("mcp", strings.TrimSpace(arg(0)+" "+strings.Join(rest, " ")))
		case "info":
			if len(args) > 1 {
				r.reply("usage: /mcp info")
				return
			}
			r.control("mcpinfo", "")
		case "help":
			r.reply(enginecmd.McpHelp())
		case "remove", "rm":
			e, err := parseMCPEdit("remove", args[1:])
			if err == nil && e.Session != "" {
				err = fmt.Errorf("--session here is this session: no session id")
			}
			if err != nil {
				r.reply("usage: /mcp remove <id> [--global|--project|--session] (bare: --global, every project)")
				return
			}
			r.control("mcp", strings.TrimSpace("remove "+e.ID+" "+scopeFlag(e.Scope)))
		case "refresh", "login", "logout":
			if len(args) != 2 {
				r.reply("usage: /mcp " + arg(0) + " <id>")
				return
			}
			r.control("mcp", arg(0)+" "+args[1])
		case "tools":
			if len(args) > 2 {
				r.reply("usage: /mcp tools [id]")
				return
			}
			id := ""
			if len(args) == 2 {
				id = args[1]
			}
			r.control("mcptools", id)
		case "mode", "via", "move":
			if _, err := mcpserver.NormalizeVia(arg(2)); len(args) < 3 || len(args) > 4 || (err != nil && arg(2) != "unset") {
				r.reply("usage: /mcp mode <id> direct|scripted|unset [--global|--project|--session] (bare: this session; via and move are the same)")
				return
			}
			r.control("mcp", "mode "+strings.Join(lowerAll(args[1:]), " "))
		case "instance":
			if _, err := mcpserver.NormalizeInstance(arg(2)); len(args) < 3 || len(args) > 4 || (err != nil && arg(2) != "unset") {
				r.reply("usage: /mcp instance <id> shared|session|agent|unset [--global|--project|--session] (bare: this session)")
				return
			}
			r.control("mcp", "instance "+strings.Join(lowerAll(args[1:]), " "))
		case "toggle":
			if len(args) < 4 || len(args) > 5 {
				r.reply("usage: /mcp toggle <id> <tool> on|off|unset [--global|--project|--session] (bare: this session)")
				return
			}
			// The tool name keeps its case: a server's tools are case-sensitive.
			r.control("mcptools", "toggle "+arg(1)+" "+args[2]+" "+strings.Join(lowerAll(args[3:]), " "))
		case "unset":
			if len(args) != 3 {
				r.reply("usage: /mcp unset <id> --project|--session")
				return
			}
			r.server(arg(1), "unset "+arg(2))
		default:
			// An action no server knows is answered once, here: sent on, every
			// server said the same usage line (USER 2026-10-24, "/mcp inf9").
			if a := arg(0); a != "" && !enginecmd.ServerActions[a] {
				r.reply(enginecmd.UnknownMCPAction(a))
				return
			}
			target := enginecmd.AllServers
			if len(args) > 1 && !strings.HasPrefix(args[1], "-") {
				target = arg(1)
			}
			action := arg(0)
			if len(args) > 2 {
				action += " " + strings.Join(lowerAll(args[2:]), " ")
			}
			if target == enginecmd.AllServers && len(args) > 1 {
				r.reply("usage: /mcp " + arg(0) + " <id> [--global|--project|--session] — a switch names its server")
				return
			}
			r.server(target, action)
		}
	case "rephrase":
		// Bare or status reports; only on/off change it (the engine toggle
		// reads anything else as off).
		// The engine's toggle sends no message of its own (the TUI prints
		// one), so the answer is said here.
		switch arg(0) {
		case "on", "off":
			r.control(name, arg(0))
			r.reply("rephrase: " + arg(0))
		case "prompt": // show it, set it (the rest of the line, as typed), or default
			r.control(name, strings.TrimSpace("prompt "+strings.Join(args[1:], " ")))
		default:
			r.reply("rephrase: " + textfmt.OnOff(enginecmd.RephraseOn))
		}
	case "plan":
		// Text as typed: a title or a reason keeps its case.
		switch arg(0) {
		case "":
			r.control(name, "view")
		case "mode", "approve", "tell", "clear", "unarchive", "summary", "spawn":
			r.control(name, strings.TrimSpace(arg(0)+" "+strings.Join(args[min(1, len(args)):], " ")))
		default:
			r.reply("usage: /plan [mode on|off | approve | tell <id> <text> | clear | unarchive | summary | spawn <plan.md> [--folder <dir>] [--model <m>] [--sandbox <s>]] (the plan's content changes in its file, $DUN_PLAN)")
		}
	case "journal":
		switch arg(0) {
		case "", "list", "now":
			r.control(name, arg(0))
		case "view":
			r.control(name, strings.TrimSpace("view "+arg(1)))
		default:
			r.reply("usage: /journal [view <n> | now]")
		}
	case "session-review":
		// An id keeps its case; extract takes item numbers or all.
		switch {
		case len(args) == 0:
			r.control("sessionreview", "")
		case arg(0) == "extract" && len(args) >= 2:
			r.control("sessionreview", "extract "+strings.ToLower(strings.Join(args[1:], " ")))
		case len(args) == 1 && arg(0) != "extract":
			r.control("sessionreview", args[0])
		default:
			r.reply("usage: /session-review [session id] | extract <n>|all")
		}
	case "context":
		// Bare, the context as text (contextview.go); config, the settings
		// (ctxconfig: bare reports them); config loops, loop detection
		// (loopscmd.go). The TUI keeps its screen and picker (engineSlash).
		switch {
		case len(args) == 0:
			r.control(name, "")
		case arg(0) == "config" && arg(1) == "loops":
			r.control("loops", strings.Join(args[2:], " "))
		case arg(0) == "config":
			r.control("ctxconfig", strings.Join(args[1:], " "))
		default:
			r.reply("usage: /context [config [--max N] [--compact-buffer N] [--tool-lod N] [--recap-nudge N] | config loops [off|count|cut | tolerance N|default | tools N|count|default]]")
		}
	case "effort":
		r.control(name, arg(0))
	case "model":
		// Bare, every role's model as text; caps and probe [role], the
		// model's capabilities (capscmd.go); the rest sets a model
		// (modelview.go). As typed: a model id keeps its case. The TUI
		// keeps its window and picker (engineSlash).
		r.control(name, strings.Join(args, " "))
	case "usage":
		// Bare, the session's usage as text (usageview.go); spend with an
		// action, the spend control (spendcmd.go), which every client's
		// Spend tab uses; bare spend, repairs and perf, as text. The TUI
		// keeps its tabs (engineSlash).
		switch {
		case len(args) == 0:
			r.control(name, "")
		case arg(0) == "spend" && len(args) > 1:
			r.control("spend", strings.Join(lowerAll(args[1:]), " "))
		case len(args) == 1 && (arg(0) == "spend" || arg(0) == "repairs" || arg(0) == "perf"):
			r.control(name, arg(0))
		default:
			r.reply("usage: /usage [spend [reconcile <usd> | budget <usd>|off | login] | repairs | perf]")
		}
	case "config":
		// Bare, the session's model settings as text; reset <role> and
		// effort <tier> <value> save through the TUI roles window's writer
		// (configview.go). The TUI keeps its own (engineSlash).
		switch {
		case len(args) == 0:
			r.control(name, "")
		case len(args) == 2 && arg(0) == "reset", len(args) == 3 && arg(0) == "effort":
			r.control(name, strings.Join(lowerAll(args), " "))
		default:
			r.reply(enginecmd.ConfigUsage)
		}
	case "status":
		// This session as text (statusview.go). The TUI keeps its rows.
		if len(args) > 0 {
			r.reply("usage: /status")
			return
		}
		r.control(name, "")
	case "file":
		// The path as typed: its case matters.
		switch {
		case len(args) == 0:
			r.control("files", "")
		case slices.Contains([]string{"add", "remove", "unset", "on", "off", "mode", "index"}, arg(0)) && len(args) >= 2:
			// Every verb fileCmd has (filecmd.go): /file mode . read was
			// refused here before 2026-12-18 though /file's status line
			// offers it.
			r.control("files", arg(0)+" "+strings.Join(args[1:], " "))
		default:
			r.reply("usage: " + fileUsage)
		}
	case "media", "limits", "budget":
		r.control(name, strings.Join(args, " "))
	case "retry":
		r.control(name, strings.Join(args, " "))
	case "suggest":
		r.control(name, arg(0))
		switch arg(0) {
		case "on", "off", "auto":
			r.reply("suggestions: " + arg(0))
		}
	case "isolate", "docker", "worktree": // docker, worktree new: isolateAlias
		if name == "isolate" && arg(0) == "docker" && arg(1) == "image" {
			// The image or path keeps its case and its words.
			r.control(name, strings.Join(append([]string{"docker", "image"}, args[2:]...), " "))
			break
		}
		r.control(name, arg(0))
	case "artifact":
		// The file and message keep their case.
		if _, _, err := parseArtifactChat(strings.Join(args, " ")); err != nil {
			r.reply(err.Error())
			return
		}
		r.control(name, strings.Join(args, " "))
	case "jobs":
		switch {
		case len(args) == 0 || (arg(0) == "list" && len(args) == 1):
			r.control(name, "")
		case arg(0) == "clear" && len(args) == 1:
			r.control(name, "clear")
		case arg(0) == "kill" && len(args) == 2 && arg(1) == "all":
			r.control(name, "kill all")
		case arg(0) == "kill" && len(args) == 2 && isJobID(args[1]):
			r.control(name, "kill "+strings.TrimPrefix(args[1], "#"))
		default:
			r.reply("usage: /jobs [kill <n>|kill all|clear]")
		}
	case "rules":
		switch {
		case len(args) == 0:
			r.control(name, "")
		case (arg(0) == harness.RulesFull || arg(0) == harness.RulesSummary || arg(0) == harness.RulesIndex) &&
			(len(args) == 1 || len(args) == 2 && strings.HasPrefix(args[1], "--")):
			r.control(name, strings.Join(append([]string{arg(0)}, args[1:]...), " "))
		case (arg(0) == "on" || arg(0) == "off" || arg(0) == "unset" || arg(0) == "mode" || arg(0) == "add" || arg(0) == "remove") && len(args) >= 2:
			r.control(name, strings.Join(append([]string{arg(0)}, args[1:]...), " "))
		default:
			r.reply("usage: /rules [full|summary|index [--scope] | on|off|unset <file|glob> [--global|--project|--session] | add|remove <path> [--scope] | mode <mode|unset> [--scope]]")
		}
	case "skill":
		// The drafts skill extraction wrote (dun/skilldrafts.go): the
		// person's review. The rest (the list, the switches, a skill used)
		// is skillcmd.go's, the line as typed: a skill's name and the text
		// for it keep their case. The TUI keeps its own (engineSlash).
		switch arg(0) {
		case "drafts", "show", "approve", "reject":
			r.control("skilldrafts", strings.Join(args, " "))
		default:
			_, rest := textfmt.CutFields(strings.TrimPrefix(strings.TrimSpace(line), "/"), 1)
			r.control("skill", rest)
		}
	case "login":
		// /login [name]: a form asks the address and key (login.go); a
		// line with more is refused, never read for a key. /login rename
		// <old> <new> as the TUI's.
		switch {
		case len(args) == 3 && arg(0) == "rename":
			r.control("providers", "rename "+args[1]+" "+args[2])
		case len(args) > 1:
			r.reply(loginTyped)
		default:
			r.control("login", strings.Join(args, ""))
		}
	case "logout":
		if len(args) != 1 {
			r.reply("usage: /logout <provider>")
			return
		}
		r.control("providers", "logout "+args[0])
	case "provider":
		switch {
		case len(args) == 0 || len(args) == 1 && arg(0) == "list":
			r.control("providers", "")
		case arg(0) == "login" && len(args) <= 2:
			r.control("login", strings.Join(args[1:], ""))
		case arg(0) == "login":
			r.reply(loginTyped)
		case arg(0) == "logout" && len(args) == 2:
			r.control("providers", "logout "+args[1])
		default:
			r.reply(providerUsage)
		}
	case "memories":
		// The rest of the line as typed: a detail keeps its case.
		_, rest := textfmt.CutFields(strings.TrimPrefix(strings.TrimSpace(line), "/"), 1)
		r.control(name, rest)
	case "interrupt":
		r.control(name, "")
	case "discard": // the engine's control is still "close"; --forget removes the folded history now
		if arg(0) == "--forget" {
			r.control("close", "--forget")
		} else {
			r.control("close", "")
		}
	case "remember":
		r.control(name, strings.Join(args, " "))
	case "schedule", "loop", "until":
		// The rest of the line as typed: a message keeps its case, spacing
		// and newlines. The engine parses it (schedule.go).
		_, rest := textfmt.CutFields(strings.TrimPrefix(strings.TrimSpace(line), "/"), 1)
		r.control(name, rest)
	case "clear":
		c, err := parseClear(args)
		if err != nil {
			r.reply(err.Error())
			return
		}
		r.reset(c)
	default:
		r.reply("no command /" + name)
	}
}
