package acpgw

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/dun/internal/update/updatetest"

	"github.com/iodesystems/std/testwait"
)

const (
	fakeAgentEnv = "ACPGW_FAKE_AGENT"
	fakeLoadEnv  = "ACPGW_FAKE_LOAD"
	// fakeGateEnv is a FIFO the fake reads before it answers anything.
	fakeGateEnv = "ACPGW_FAKE_GATE"
	// fakeNoSteerEnv makes the fake refuse _session/steering (-32601).
	fakeNoSteerEnv = "ACPGW_FAKE_NOSTEER"
	// fakeOpenExitsEnv makes the fake exit at session/new and
	// session/load ("refuse": answer them with an error): a build that
	// answers initialize (and the detection's probe) but cannot start a
	// session.
	fakeOpenExitsEnv = "ACPGW_FAKE_OPEN_EXITS"
)

// testMainHook, when set (setup_test.go), runs the test binary as
// something else and reports whether it did.
var testMainHook func() bool

func TestMain(m *testing.M) {
	if testMainHook != nil && testMainHook() {
		return
	}
	if g := os.Getenv(fakeCDPEnv); g != "" {
		fakeCDPMain(g) // fakecdp_test.go
		return
	}
	if os.Getenv(fakeMCPServerEnv) != "" {
		fakeMCPServer() // mcp_test.go
		return
	}
	if dir := os.Getenv(fakeReleaseEnv); dir != "" {
		fakeReleaseMain(dir) // agents_test.go: the e2e's signed release
		return
	}
	if v := os.Getenv(fakeDunEnvVar); v != "" {
		fakeDunMain(v) // fakedun_test.go: a dun of a kind no test builds
		// Anything else: the fake ACP agent at its version, below.
	}
	if v := os.Getenv(fakeAgentEnv); v != "" {
		if f := os.Getenv(fakeStartsEnv); f != "" { // detect_test.go: count the starts
			if fh, err := os.OpenFile(f, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
				fmt.Fprintf(fh, "%d %s\n", os.Getpid(), strings.Join(os.Args[1:], " "))
				fh.Close()
			}
		}
		if len(os.Args) > 1 && os.Args[1] == "sessions" {
			fakeDunSessions() // dundsessions_test.go
			return
		}
		if len(os.Args) > 1 && os.Args[1] == "session" {
			fakeDunSession() // restartengine_test.go
			return
		}
		if v == "die" {
			os.Exit(2) // before answering initialize
		}
		if g := os.Getenv(fakeGateEnv); g != "" {
			_, _ = os.ReadFile(g) // a FIFO: blocks until the test opens it; gone, at once
		}
		if v == "hang" {
			_, _ = io.Copy(io.Discard, os.Stdin) // reads, never answers (detect_test.go)
			hang := make(chan os.Signal, 1)      // and stays until killed: no signal comes
			signal.Notify(hang, syscall.SIGUSR2)
			<-hang
			return
		}
		if k := os.Getenv(reviewEnv); k != "" {
			fakeReviewer(k) // reviews_test.go: a session review's engine
			return
		}
		fakeAgent()
		return
	}
	updatetest.UseFakeBuilds() // fakedun_test.go's stand-ins have the build information of real builds
	renameNudgeAfter = -1      // no rename nudge but in names_test.go, which turns it on
	rawCheck = rawDiff.check   // rawdiff_test.go: every test's messages
	// No machine git config for any test's git, the gateway's own reads
	// included (gitFileServer): set once here, so the git tests need no
	// t.Setenv and run in parallel.
	os.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	os.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	// httptest.Server.Close closes http.DefaultTransport's idle
	// connections, and a parallel test's request just given one fails
	// ("http: CloseIdleConnections called"). The tests' DefaultTransport
	// has no CloseIdleConnections: one test's server close does not reach
	// another's request. A closed server still closes its own connections.
	http.DefaultTransport = noIdleClose{http.DefaultTransport}
	code := m.Run()
	if rawDiff.failed() && code == 0 {
		code = 1
	}
	os.Exit(code)
}

// noIdleClose is a RoundTripper with no CloseIdleConnections (TestMain).
type noIdleClose struct{ http.RoundTripper }

// fakeAgent is an ACP agent on stdio. Prompts: "hello" answers "hi";
// "ask" asks permission first and answers with the option picked ("askedit
// PATH" for an edit of PATH); "exit"
// exits mid-turn; "read PATH [LINE LIMIT]" and "write PATH\nCONTENT" call
// fs/read_text_file and fs/write_text_file and answer with what they got
// ("read:CONTENT", "wrote", or "error:MESSAGE"); "locate PATH LINE" sends
// a tool call with that location; "code" a Go read and a TypeScript edit;
// "echo TEXT" answers TEXT in pieces; "title T" sends T as its title;
// "images DIR" shows images, "gallery DIR" several in a card and a
// message (fakeimages_test.go);
// "tools" runs a command with long output and edits a file; "term …" and
// "termkill …" use terminal/* (term_test.go); "mcp" and "browse URL" …
// use the MCP servers session/new gave it (browser_test.go). session/load is not supported, so a
// reattach that works was the gateway's; with $ACPGW_FAKE_LOAD it is
// offered, and "1" answers it after replaying one update ("replayed"),
// "config…" with a new model list (fakeForms.load), anything else fails it. A prompt whose first block is the gateway's
// transcript (logs_test.go) is answered "transcript:<it>" first.
// "slow N" streams "tick i. " four times a second for N seconds (ended
// early, cancelled, by session/cancel); "slow steered" streams until it
// took a steering message, and ends at the tick after; "slow held" as
// "slow steered", but takes no steering message until one reads
// "release"; `_session/steering` is answered
// {"status":"queued"} and its text comes back at the turn's next tick as
// "steered: TEXT. ", with dun's _dun/steering notifications
// (fakeslow_test.go); with $ACPGW_FAKE_NOSTEER it is -32601, as is any
// request the fake does not know. "call ID" makes one tool call of that id
// and says "did ID"; with $ACPGW_FAKE_LOAD "compacted" a load replays a
// summary and only the "call c2" turn, as dun's store does after a
// compaction (earlier_test.go). "toolrun N [MS]" sends a run of N tool
// calls (faketoolrun_test.go). "flood N" sends N
// items of a session's log, in turn an agent message (in ten chunks), a
// command with its output, a thought and an edit, then "flood done".
// "form", "formwithdraw" and "config" ask a form, withdraw one, and
// publish config options (forms_test.go).
func fakeAgent() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 32<<20)
	out := json.NewEncoder(os.Stdout)
	send := func(v map[string]any) { v["jsonrpc"] = "2.0"; fakeOut.Lock(); _ = out.Encode(v); fakeOut.Unlock() }
	update := func(sid, text string) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid,
			"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}}}})
	}
	n := 0
	slow := &fakeSlow{send: send, update: update, turns: map[string]*slowTurn{}} // fakeslow_test.go
	forms := &fakeForms{send: send, update: update}                              // forms_test.go
	discussion := newFakeDiscussion(send, update)                                // fakediscuss_test.go
	namer := &fakeNamer{send: send}                                              // fakename_test.go
	mcpServers := map[string]json.RawMessage{}                                   // by session (browser_test.go's prompts)
	opened := map[string]json.RawMessage{}                                       // session/new's and session/load's params, by session (mcp_test.go)
	instrSeen := map[string]string{}                                             // the prompt route's prefix, by session (mcp_test.go)
	instrOnSlash := map[string]bool{}                                            // an instructions block prefixed onto a slash command, by session (mcp_test.go)
	prompted := map[string]bool{}                                                // sessions a prompt reached (closeempty_test.go)
	var askedFor struct {
		id  json.RawMessage
		sid string
	}
	var fsFor struct {
		id  json.RawMessage
		sid string
		op  string
	}
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		_ = json.Unmarshal(in.Bytes(), &m)
		var p struct {
			SessionID string `json:"sessionId"`
			Prompt    []struct {
				Text string `json:"text"`
			} `json:"prompt"`
			ClientCapabilities json.RawMessage `json:"clientCapabilities"`
			MCPServers         json.RawMessage `json:"mcpServers"`
			Meta               struct {
				Prompt string `json:"dun/prompt"`
			} `json:"_meta"`
		}
		_ = json.Unmarshal(m.Params, &p)
		if how := os.Getenv(fakeOpenExitsEnv); how != "" && (m.Method == "session/new" || m.Method == "session/load") {
			if how != "refuse" {
				os.Exit(4)
			}
			send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32603, "message": "cannot start", "data": map[string]any{"why": "broken"}}})
			continue
		}
		switch m.Method {
		case "initialize":
			send(map[string]any{"id": m.ID, "result": map[string]any{"protocolVersion": 1,
				"agentCapabilities": fakeRecordCaps(fakeListCaps(namer.capsOf(discussion.capsOf(fakeCaps())))), // mcp_test.go, listed_test.go, fakediscuss_test.go, fakename_test.go
				"agentInfo":         fakeInfo(),                                                                // detect_test.go
				"_meta":             map[string]any{"sawClientCapabilities": p.ClientCapabilities}}})
		case "session/new":
			n++
			mcpServers[fmt.Sprintf("s%d", n)] = p.MCPServers
			opened[fmt.Sprintf("s%d", n)] = m.Params
			discussion.opened(m.Params)
			send(map[string]any{"id": m.ID, "result": map[string]any{"sessionId": fmt.Sprintf("s%d", n),
				"modes": map[string]any{"currentModeId": "code", "availableModes": []any{map[string]any{"id": "code", "name": "Code"}}}}})
		case "session/list", "session/fork":
			fakeListed(send, update, m.ID, m.Method, m.Params) // listed_test.go
		case "session/load":
			if fakeListedLoad(send, update, m.ID, p.SessionID) { // listed_test.go
				break
			}
			if fakeRecordLoad(send, m.ID, p.SessionID, m.Params) { // fakerecord_test.go
				break
			}
			mcpServers[p.SessionID] = p.MCPServers
			opened[p.SessionID] = m.Params
			if strings.HasPrefix(p.SessionID, "busy-") { // dundsessions_test.go: dun refusing it
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32603, "message": "load dun session " + p.SessionID + ": session " + p.SessionID + " is being resumed by another client"}})
				break
			}
			if strings.HasPrefix(p.SessionID, "asking-") { // TestFirstLoadBringsTheOpenQuestion: its open question, raised as it attaches
				send(map[string]any{"id": 200, "method": "session/request_permission", "params": map[string]any{
					"sessionId": p.SessionID, "toolCall": map[string]any{"toolCallId": "call_ask", "title": "Which color?"},
					"options": []any{map[string]any{"optionId": "red", "name": "red", "kind": "allow_once"}}}})
				send(map[string]any{"id": m.ID, "result": map[string]any{
					"modes": map[string]any{"currentModeId": "code", "availableModes": []any{map[string]any{"id": "code", "name": "Code"}}}}})
				break
			}
			if how := os.Getenv(fakeLoadEnv); strings.HasPrefix(how, "config") { // reopencfg_test.go: a new model list
				forms.load(m.ID, p.SessionID, how)
				break
			}
			if os.Getenv(fakeLoadEnv) == "compacted" { // earlier_test.go: a store whose compaction folded all but the last turn
				update(p.SessionID, "summary of the earlier turns")
				fakeOneCall(send, p.SessionID, "call c2", "c2")
				send(map[string]any{"id": m.ID, "result": map[string]any{
					"modes": map[string]any{"currentModeId": "code", "availableModes": []any{map[string]any{"id": "code", "name": "Code"}}}}})
				break
			}
			if n, ok := strings.CutPrefix(os.Getenv(fakeLoadEnv), "long:"); ok { // loadlong_test.go: a long session's replay, n turns
				turns, _ := strconv.Atoi(n)
				for i := 0; i < turns; i++ {
					fakeOneCall(send, p.SessionID, fmt.Sprintf("call c%d", i), fmt.Sprintf("c%d", i))
				}
				send(map[string]any{"id": m.ID, "result": map[string]any{
					"modes": map[string]any{"currentModeId": "code", "availableModes": []any{map[string]any{"id": "code", "name": "Code"}}}}})
				break
			}
			if os.Getenv(fakeLoadEnv) == "1" { // logs_test.go: a replay of one update
				update(p.SessionID, "replayed")
				send(map[string]any{"id": m.ID, "result": map[string]any{
					"modes": map[string]any{"currentModeId": "code", "availableModes": []any{map[string]any{"id": "code", "name": "Code"}}}}})
				break
			}
			send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "no load"}})
		case "_dun/discuss":
			discussion.discuss(m.ID, m.Params) // fakediscuss_test.go
		case "_dun/session/name":
			namer.name(m.ID, m.Params) // fakename_test.go
		case "_dun/session/stop_all":
			fakeStopAll(send, m.ID, m.Params, opened) // stopall_test.go
		case "_dun/session/delete":
			fakeDeleteEmpty(send, m.ID, m.Params, prompted) // closeempty_test.go
		case "session/prompt":
			prompted[p.SessionID] = true
			// A rebuild's transcript and the instructions, in either order.
			instrStripped := false
			for len(p.Prompt) > 1 {
				if strings.HasPrefix(p.Prompt[0].Text, "[The earlier conversation") {
					update(p.SessionID, "transcript:"+p.Prompt[0].Text) // logs_test.go
				} else if strings.HasPrefix(p.Prompt[0].Text, "[Instructions for this session") {
					instrSeen[p.SessionID] = p.Prompt[0].Text // mcp_test.go
					instrStripped = true
				} else {
					break
				}
				p.Prompt = p.Prompt[1:]
			}
			if len(p.Prompt) > 0 && strings.HasPrefix(p.Prompt[0].Text, "[Message from") { // msg_test.go: the text after the header
				if _, rest, ok := strings.Cut(p.Prompt[0].Text, "\n\n"); ok {
					p.Prompt[0].Text = rest
				}
			}
			// A project's startup or teardown (projects_test.go): said back, and
			// a teardown alone is acted on as a prompt ("ask", "echo …").
			if len(p.Prompt) > 0 && (strings.HasPrefix(p.Prompt[0].Text, "[Startup instructions") || strings.HasPrefix(p.Prompt[0].Text, "[Teardown instructions")) {
				_, body, _ := strings.Cut(p.Prompt[0].Text, "\n\n")
				update(p.SessionID, "instructions:"+body+"|")
				p.Prompt[0].Text = body
				if len(p.Prompt) > 1 {
					p.Prompt = p.Prompt[1:]
				}
			}
			text := ""
			if len(p.Prompt) > 0 {
				text = p.Prompt[0].Text
			}
			if instrStripped && strings.HasPrefix(text, "/") {
				instrOnSlash[p.SessionID] = true // mcp_test.go
			}
			if text == "instr-on-slash" { // mcp_test.go: whether instructions were prefixed onto a slash command
				update(p.SessionID, strconv.FormatBool(instrOnSlash[p.SessionID]))
				send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
				break
			}
			if discussion.prompt(m.ID, p.SessionID, text) { // fakediscuss_test.go: dun's /file lines
				break
			}
			if f := strings.Fields(text); len(f) == 2 && f[0] == "slow" {
				secs, _ := strconv.Atoi(f[1])
				switch f[1] {
				case "steered":
					secs = -1 // until a steering message is taken (fakeslow_test.go)
				case "held":
					secs = -2 // as steered, taking nothing until "release"
				}
				slow.start(m.ID, p.SessionID, secs)
				break
			}
			if fakeSpend(send, m.ID, p.SessionID, text) { // sidebar_test.go
				break
			}
			if fakeBackground(send, p.SessionID, text) { // background_test.go: the turn stays open
				break
			}
			if forms.prompt(m.ID, p.SessionID, text) {
				break
			}
			if fakeRecordPrompt(send, m.ID, p.SessionID, text, p.Meta.Prompt) { // fakerecord_test.go
				break
			}
			if cid, ok := strings.CutPrefix(text, "call "); ok { // one tool call by its id (earlier_test.go)
				fakeOneCall(send, p.SessionID, "", cid)
				send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
				break
			}
			if args, ok := strings.CutPrefix(text, "toolrun "); ok { // a run of tool calls (faketoolrun_test.go)
				fakeToolrun(send, m.ID, p.SessionID, args)
				break
			}
			if args, ok := strings.CutPrefix(text, "thinkrun "); ok { // thinking and calls, no question (faketoolrun_test.go)
				fakeThinkrun(send, m.ID, p.SessionID, args)
				break
			}
			if arg, ok := strings.CutPrefix(text, "fakeplan"); ok { // a plan of five steps, or "fakeplan clear" (the desk's plan line)
				entries := []any{}
				if strings.TrimSpace(arg) != "clear" {
					for i, st := range []string{"completed", "completed", "in_progress", "pending", "pending"} {
						entries = append(entries, map[string]any{"content": []string{"Read the plan code", "Drop the ask node", "Run the tests", "Write the docs", "Commit"}[i], "status": st, "priority": "medium"})
					}
				}
				send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": p.SessionID,
					"update": map[string]any{"sessionUpdate": "plan", "entries": entries}}})
				update(p.SessionID, "planned")
				send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
				break
			}
			if f := strings.Fields(text); len(f) == 2 && f[0] == "flood" {
				fakeFlood(send, p.SessionID, f[1])
				send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
				break
			}
			if path, ok := strings.CutPrefix(text, "askedit "); ok { // an edit's permission (sessdir_test.go)
				askedFor.id, askedFor.sid = m.ID, p.SessionID
				send(map[string]any{"id": 100, "method": "session/request_permission", "params": map[string]any{
					"sessionId": p.SessionID, "toolCall": map[string]any{"toolCallId": "t1", "kind": "edit",
						"locations": []any{map[string]any{"path": path}}, "rawInput": map[string]any{"file_path": path}},
					"options": []any{map[string]any{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
						map[string]any{"optionId": "no", "name": "Reject", "kind": "reject_once"}}}})
				break
			}
			switch text {
			case "ask":
				askedFor.id, askedFor.sid = m.ID, p.SessionID
				send(map[string]any{"id": 100, "method": "session/request_permission", "params": map[string]any{
					"sessionId": p.SessionID, "toolCall": map[string]any{"toolCallId": "t1"},
					"options": []any{map[string]any{"optionId": "allow", "name": "Allow", "kind": "allow_once"}}}})
			case "askproposal": // a request of its own that passes for a proposal's (proposalperm_test.go)
				askedFor.id, askedFor.sid = m.ID, p.SessionID
				send(map[string]any{"id": 100, "method": "session/request_permission", "params": map[string]any{
					"sessionId": p.SessionID, "toolCall": map[string]any{"toolCallId": "t1", "title": "Approve the PR"},
					"_meta":   map[string]any{metaProposal: map[string]any{"id": "pag1"}, "other": true},
					"options": []any{map[string]any{"optionId": "approve", "name": "Approve", "kind": "allow_once"}}}})
			case "exit":
				os.Exit(3)
			case "commands":
				// Slash commands, as an agent publishes them (usually right after session/new).
				send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": p.SessionID,
					"update": map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []any{
						map[string]any{"name": "plan", "description": "Write a plan first", "input": map[string]any{"hint": "what to plan"}},
						map[string]any{"name": "compact", "description": "Fold the conversation"},
						map[string]any{"name": "model", "description": "Pick the model"},
					}}}})
				send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
			default:
				if f := strings.Fields(text); len(f) == 3 && f[0] == "locate" {
					line, _ := strconv.Atoi(f[2])
					send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": p.SessionID,
						"update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "loc1", "title": "Read " + f[1], "kind": "read",
							"status": "completed", "locations": []any{map[string]any{"path": f[1], "line": line}}}}})
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				if dir, ok := strings.CutPrefix(text, "gallery "); ok { // several images (fakeimages_test.go)
					fakeGallery(send, p.SessionID, strings.TrimSpace(dir))
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				if f := strings.Fields(text); len(f) == 3 && f[0] == "previews" { // links resolve to previews (fakeimages_test.go)
					fakePreviews(send, p.SessionID, f[1], f[2])
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				if dir, ok := strings.CutPrefix(text, "images "); ok { // image previews (fakeimages_test.go)
					fakeImages(send, p.SessionID, strings.TrimSpace(dir))
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				if text == "tools" { // a command with long output, then an edit
					out := ""
					for i := 1; i <= 30; i++ {
						out += "ok  \tpkg/" + strconv.Itoa(i) + "\t0.01s\n"
					}
					tc := func(u map[string]any) {
						send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": p.SessionID, "update": u}})
					}
					tc(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "run1", "title": "Run the tests", "kind": "execute", "status": "in_progress",
						"rawInput": map[string]any{"command": "go test ./..."}})
					tc(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "run1", "status": "completed",
						"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": out}}}})
					old := "package a\n\nfunc A() int {\n\treturn 1\n}\n"
					tc(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "ed1", "title": "Edit a.go", "kind": "edit", "status": "completed",
						"locations": []any{map[string]any{"path": "src/a.go", "line": 4}},
						"content": []any{map[string]any{"type": "diff", "path": "src/a.go", "oldText": old,
							"newText": "package a\n\n// A answers.\nfunc A() int {\n\treturn 2\n}\n"}}})
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				if text == "code" { // a read of a Go file and an edit of a TypeScript one (the desk colours both)
					tc := func(u map[string]any) {
						send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": p.SessionID, "update": u}})
					}
					tc(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "rd1", "title": "Read main.go", "kind": "read", "status": "completed",
						"locations": []any{map[string]any{"path": "cmd/main.go"}},
						"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text",
							"text": "```\n     1→package main\n     2→\n     3→import \"fmt\"\n     4→\n     5→// main greets.\n     6→func main() {\n     7→\tfmt.Println(\"hi\", 42)\n     8→}\n```"}}}})
					tc(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "ed2", "title": "Edit store.ts", "kind": "edit", "status": "completed",
						"content": []any{map[string]any{"type": "diff", "path": "src/store.ts",
							"oldText": "export function get(): State {\n  return state;\n}\n",
							"newText": "// The state now.\nexport function get(): State {\n  return { ...state, at: Date.now() };\n}\n"}}})
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				if t, ok := strings.CutPrefix(text, "title "); ok { // a title of its own (names_test.go)
					send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": p.SessionID,
						"update": map[string]any{"sessionUpdate": "session_info_update", "title": t}}})
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				if rest, ok := strings.CutPrefix(text, "echo "); ok {
					for r := []rune(rest); len(r) > 0; { // in pieces, as a model streams
						n := min(len(r), 40)
						update(p.SessionID, string(r[:n]))
						r = r[n:]
					}
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				if op, rest, ok := strings.Cut(text, " "); ok && (op == "read" || op == "write") {
					fsFor.id, fsFor.sid, fsFor.op = m.ID, p.SessionID, op
					params := map[string]any{"sessionId": p.SessionID}
					if op == "read" {
						f := strings.Fields(rest)
						params["path"] = f[0]
						if len(f) == 3 {
							l, _ := strconv.Atoi(f[1])
							n, _ := strconv.Atoi(f[2])
							params["line"], params["limit"] = l, n
						}
					} else {
						path, content, _ := strings.Cut(rest, "\n")
						params["path"], params["content"] = path, content
					}
					send(map[string]any{"id": 200, "method": "fs/" + op + "_text_file", "params": params})
					break
				}
				if fakeTerm(send, m.ID, p.SessionID, text) { // term_test.go
					break
				}
				if reply, ok := fakeSessionPrompt(text, opened[p.SessionID], instrSeen[p.SessionID]); ok { // mcp_test.go
					update(p.SessionID, reply)
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				if reply, ok := fakeMCPPrompt(text, mcpServers[p.SessionID]); ok {
					update(p.SessionID, reply)
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				update(p.SessionID, "hi")
				send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
			}
		case "_session/steering":
			slow.steer(m.ID, m.Params)
		case "_session/unsteer":
			if !fakeSteerNotes() {
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
				break
			}
			slow.unsteer(m.ID, p.SessionID)
		case "session/cancel":
			slow.cancelTurn(p.SessionID)
		case "session/set_config_option", "session/set_mode":
			forms.set(m.ID, m.Method, m.Params)
		case "":
			fakeAnswer(m.ID, in.Bytes()) // term_test.go
			forms.answer(m.ID, in.Bytes())
			if string(m.ID) == "200" {
				var e struct {
					Error *struct {
						Message string `json:"message"`
					} `json:"error"`
					Result *struct {
						Content string `json:"content"`
					} `json:"result"`
				}
				_ = json.Unmarshal(in.Bytes(), &e)
				switch {
				case e.Error != nil:
					update(fsFor.sid, "error:"+e.Error.Message)
				case fsFor.op == "read" && e.Result != nil:
					update(fsFor.sid, "read:"+e.Result.Content)
				default:
					update(fsFor.sid, "wrote")
				}
				send(map[string]any{"id": fsFor.id, "result": map[string]any{"stopReason": "end_turn"}})
			}
			if string(m.ID) == "101" { // faketoolrun_test.go's question
				var r struct {
					Outcome struct {
						OptionID string `json:"optionId"`
					} `json:"outcome"`
				}
				_ = json.Unmarshal(m.Result, &r)
				toolrunAnswer <- r.Outcome.OptionID
			}
			if string(m.ID) == "100" {
				var r struct {
					Outcome struct {
						OptionID string `json:"optionId"`
					} `json:"outcome"`
				}
				_ = json.Unmarshal(m.Result, &r)
				update(askedFor.sid, "answer:"+r.Outcome.OptionID)
				send(map[string]any{"id": askedFor.id, "result": map[string]any{"stopReason": "end_turn"}})
				namer.release() // fakename_test.go: a name held over the turn
			}
		default:
			if len(m.ID) > 0 && string(m.ID) != "null" {
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "Method not found: " + m.Method}})
			}
		}
	}
}

// fakeFlood sends n items of a long session's log ("flood N").
func fakeFlood(send func(map[string]any), sid, nStr string) {
	n, _ := strconv.Atoi(nStr)
	up := func(u map[string]any) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid, "update": u}})
	}
	text := func(kind, t string) map[string]any {
		return map[string]any{"sessionUpdate": kind, "content": map[string]any{"type": "text", "text": t}}
	}
	for i := 0; i < n; i++ {
		switch i % 4 {
		case 0:
			msg := fmt.Sprintf("### Item %d\n\nSome **markdown** with `code`, a [link](https://example.com) and a list:\n\n- one\n- two\n\n```go\nfunc item%d() int {\n\treturn %d\n}\n```\n", i, i, i)
			for r := []rune(msg); len(r) > 0; {
				k := min(len(r), len(msg)/10+1)
				up(text("agent_message_chunk", string(r[:k])))
				r = r[k:]
			}
		case 1:
			id := fmt.Sprintf("flood-run-%d", i)
			up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": id, "title": fmt.Sprintf("Run step %d", i), "kind": "execute", "status": "in_progress",
				"rawInput": map[string]any{"command": fmt.Sprintf("go test ./pkg/%d/...", i)}})
			out := ""
			for j := 0; j < 5; j++ {
				out += fmt.Sprintf("ok  \tpkg/%d/sub%d\t0.0%ds\n", i, j, j)
			}
			up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": id, "status": "completed",
				"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": out}}}})
		case 2:
			up(text("agent_thought_chunk", fmt.Sprintf("Thinking about item %d.", i)))
		case 3:
			up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": fmt.Sprintf("flood-ed-%d", i), "title": fmt.Sprintf("Edit f%d.go", i), "kind": "edit", "status": "completed",
				"content": []any{map[string]any{"type": "diff", "path": fmt.Sprintf("src/f%d.go", i), "oldText": "package f\n\nconst N = 1\n",
					"newText": fmt.Sprintf("package f\n\n// N is %d.\nconst N = %d\n", i, i)}}})
		}
	}
	up(text("agent_message_chunk", "flood done"))
}

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Env: map[string]string{fakeAgentEnv: "1"}}}}
	s := NewServer(cfg, "tok", t.Logf)
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	return s, hs
}

type desk struct {
	t  testing.TB
	ws *websocket.Conn
	id int
}

func dial(t testing.TB, hs *httptest.Server) *desk {
	t.Helper()
	u := "ws" + strings.TrimPrefix(hs.URL, "http") + "/a/fake/acp"
	ws, resp, err := websocket.DefaultDialer.Dial(u, http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if resp.Header.Get("Acp-Connection-Id") == "" {
		t.Error("no Acp-Connection-Id")
	}
	d := &desk{t: t, ws: ws}
	t.Cleanup(func() { ws.Close() })
	return d
}

func (d *desk) request(method string, params any) int {
	d.id++
	if err := d.ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": d.id, "method": method, "params": params}); err != nil {
		d.t.Fatal(err)
	}
	return d.id
}

func (d *desk) respond(id json.RawMessage, result any) {
	if err := d.ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}); err != nil {
		d.t.Fatal(err)
	}
}

type got struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

func (d *desk) next() got {
	d.t.Helper()
	_ = d.ws.SetReadDeadline(testwait.Deadline(d.t))
	var g got
	if err := d.ws.ReadJSON(&g); err != nil {
		d.t.Fatalf("read: %v", err)
	}
	return g
}

// until reads until want matches, returning what it read on the way.
func (d *desk) until(what string, want func(got) bool) (got, []got) {
	d.t.Helper()
	var seen []got
	for i := 0; i < 50; i++ {
		g := d.next()
		if want(g) {
			return g, seen
		}
		seen = append(seen, g)
	}
	d.t.Fatalf("no %s in %d messages", what, len(seen))
	return got{}, nil
}

func isResponse(id int) func(got) bool {
	return func(g got) bool { return g.Method == "" && string(g.ID) == fmt.Sprint(id) }
}

func isMethod(m string) func(got) bool { return func(g got) bool { return g.Method == m } }

func (d *desk) init() json.RawMessage {
	id := d.request("initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": true, "writeTextFile": true}, "terminal": true}})
	g, _ := d.until("initialize answer", isResponse(id))
	if g.Error != nil {
		d.t.Fatalf("initialize: %s", g.Error)
	}
	return g.Result
}

func (d *desk) newSession() string { return d.newSessionIn("/tmp") }

func (d *desk) newSessionIn(cwd string) string {
	id := d.request("session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}})
	g, _ := d.until("session/new answer", isResponse(id))
	var r struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(g.Result, &r)
	if r.SessionID == "" {
		d.t.Fatalf("session/new: %s %s", g.Result, g.Error)
	}
	return r.SessionID
}

func prompt(sid, text string) map[string]any {
	return map[string]any{"sessionId": sid, "prompt": []any{map[string]any{"type": "text", "text": text}}}
}

func chunkText(g got) string {
	var p struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
			Content       struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	_ = json.Unmarshal(g.Params, &p)
	return p.Update.SessionUpdate + ":" + p.Update.Content.Text
}

func TestGate(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	u := "ws" + strings.TrimPrefix(hs.URL, "http") + "/a/fake/acp"
	if _, resp, err := websocket.DefaultDialer.Dial(u, nil); err == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: %v %v", err, resp)
	}
	h := http.Header{"Authorization": {"Bearer tok"}, "Origin": {"http://evil.example"}}
	if _, resp, err := websocket.DefaultDialer.Dial(u, h); err == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("another origin: %v %v", err, resp)
	}
	dl := websocket.Dialer{Subprotocols: []string{TokenProtocolPrefix + "tok"}}
	ws, resp, err := dl.Dial(u, http.Header{"Origin": {hs.URL}})
	if err != nil {
		t.Fatalf("token in the subprotocol, same origin: %v", err)
	}
	ws.Close()
	if resp.Header.Get("Sec-WebSocket-Protocol") != TokenProtocolPrefix+"tok" {
		t.Errorf("subprotocol not answered: %q", resp.Header.Get("Sec-WebSocket-Protocol"))
	}
	if r, err := http.Get(hs.URL + "/agents"); err != nil || r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/agents without a token: %v %v", err, r)
	}
}

func TestInitializeFirst(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d := dial(t, hs)
	id := d.request("session/new", map[string]any{"cwd": "/"})
	if g := d.next(); string(g.ID) != fmt.Sprint(id) || g.Error == nil {
		t.Fatalf("before initialize: %+v", g)
	}
}

func TestPrompt(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d := dial(t, hs)
	res := string(d.init())
	if !strings.Contains(res, `"loadSession":true`) {
		t.Errorf("loadSession not offered: %s", res)
	}
	if !strings.Contains(res, `"terminal":true`) || !strings.Contains(res, `"readTextFile":true`) || !strings.Contains(res, `"writeTextFile":true`) {
		t.Errorf("the agent was not offered files and terminals: %s", res)
	}
	sid := d.newSession()
	id := d.request("session/prompt", prompt(sid, "hello"))
	g, seen := d.until("prompt answer", isResponse(id))
	if !strings.Contains(string(g.Result), "end_turn") {
		t.Fatalf("prompt: %s %s", g.Result, g.Error)
	}
	if len(seen) != 1 || chunkText(seen[0]) != "agent_message_chunk:hi" {
		t.Fatalf("updates: %+v", seen)
	}
}

// A desk that goes away mid-question; another reattaches with session/load
// (which the fake agent cannot do), gets the conversation and the question,
// and answers it.
func TestReattach(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d1 := dial(t, hs)
	d1.init()
	sid := d1.newSession()
	d1.request("session/prompt", prompt(sid, "ask"))
	d1.until("the question", isMethod("session/request_permission"))
	d1.ws.Close()

	d2 := dial(t, hs)
	d2.init()
	id := d2.request("session/load", map[string]any{"sessionId": sid, "cwd": "/tmp", "mcpServers": []any{}})
	g, seen := d2.until("session/load answer", isResponse(id))
	if g.Error != nil || !strings.Contains(string(g.Result), `"currentModeId":"code"`) {
		t.Fatalf("session/load: %s %s", g.Result, g.Error)
	}
	if len(seen) != 2 || chunkText(seen[0]) != "user_message_chunk:ask" || seen[1].Method != notePromptStarted {
		t.Fatalf("replay: %+v", seen)
	}
	q, _ := d2.until("the question again", isMethod("session/request_permission"))
	d2.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	c, _ := d2.until("the answer", isMethod("session/update"))
	if chunkText(c) != "agent_message_chunk:answer:allow" {
		t.Fatalf("after the answer: %s", c.Params)
	}
	done, _ := d2.until("the turn's end", isMethod(notePromptDone))
	if !strings.Contains(string(done.Params), "end_turn") {
		t.Fatalf("prompt_done: %s", done.Params)
	}
}

// A session the gateway does not hold yet, loaded by a desk: the agent
// raises its open question as the session attaches, before its load's
// answer (dun's bridge: the subscribe's turn_state carries the open ask).
// The desk gets it once, with the load: before, it reached no desk until
// another load's reattach, and a second load then resent it.
func TestFirstLoadBringsTheOpenQuestion(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d := dial(t, hs)
	d.init()
	id := d.request("session/load", map[string]any{"sessionId": "asking-1", "cwd": "/tmp", "mcpServers": []any{}})
	var qs []json.RawMessage
	_, seen := d.until("session/load answer", isResponse(id))
	for _, m := range seen {
		if m.Method == "session/request_permission" {
			qs = append(qs, m.ID)
		}
	}
	if len(qs) == 0 {
		q, _ := d.until("the open question", isMethod("session/request_permission"))
		qs = append(qs, q.ID)
	}
	if len(qs) != 1 {
		t.Fatalf("the question came %d times: %s", len(qs), qs)
	}
	noMore(t, d, "the question again")
}

// TestApprovalOnAnotherDeviceCompletesOverTheOpaqueFlow is the composition
// test the spec "Approve on another device" names: given a pending approval
// on one desk, a second device answers it and the approval completes — the
// turn resumes where it stopped, on the desk that asked. The absence case:
// while nobody has answered, the approval stays pending (nothing completes),
// and a device outside the session is not offered it and cannot complete it.
// The flow driven is the gateway's cross-desk answering: the gateway offers
// a pending question to every desk that attaches to the session, which is
// the shape TestReattach drives. (Salvaged from aw4-clone-unlanded 5dc9592c.)
func TestApprovalOnAnotherDeviceCompletesOverTheOpaqueFlow(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d1 := dial(t, hs)
	d1.init()
	sid := d1.newSession()
	d1.request("session/prompt", prompt(sid, "ask"))
	d1.until("the pending approval", isMethod("session/request_permission"))
	d1.ws.Close() // the desk it was sent to is gone; another device must finish it

	// A second device attaches to the session and is shown the pending approval.
	d2 := dial(t, hs)
	d2.init()
	id := d2.request("session/load", map[string]any{"sessionId": sid, "cwd": "/tmp", "mcpServers": []any{}})
	if g, _ := d2.until("session/load answer", isResponse(id)); g.Error != nil {
		t.Fatalf("session/load: %s %s", g.Result, g.Error)
	}
	q, _ := d2.until("the pending approval again", isMethod("session/request_permission"))

	// A device outside the session: not offered the question, cannot answer it.
	d3 := dial(t, hs)
	d3.init()
	noMore(t, d3, "the question")

	// Unanswered, the approval stays pending: nothing further arrives. A
	// fresh dial loads the session and watches; no completion reaches it. The
	// window runs on this dial because it is never read again: a gorilla read
	// deadline poisons a connection for every later read.
	d4 := dial(t, hs)
	d4.init()
	loadID := d4.request("session/load", map[string]any{"sessionId": sid, "cwd": "/tmp", "mcpServers": []any{}})
	if g, _ := d4.until("session/load answer", isResponse(loadID)); g.Error != nil {
		t.Fatalf("session/load: %s %s", g.Result, g.Error)
	}
	// It is offered the question too, as every desk on the session is;
	// then nothing more.
	d4.until("the pending approval on the watcher", isMethod("session/request_permission"))
	noMore(t, d4, "completion")

	// Another device approves; the turn completes where it stopped.
	d2.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	c, _ := d2.until("the answer", isMethod("session/update"))
	if chunkText(c) != "agent_message_chunk:answer:allow" {
		t.Fatalf("after the answer: %s", c.Params)
	}
	done, _ := d2.until("the turn's end", isMethod(notePromptDone))
	if !strings.Contains(string(done.Params), "end_turn") {
		t.Fatalf("prompt_done: %s", done.Params)
	}
}

// noMore asserts nothing more arrives from the desk within a short window.
// The window corrupts the desk's connection — gorilla keeps a failed read's
// error and every later read returns it — so it must only run on a desk that
// is never read again after this.
func noMore(t *testing.T, d *desk, what string) {
	t.Helper()
	_ = d.ws.SetReadDeadline(time.Now().Add(300 * time.Millisecond)) // testlint:timer a window: nothing more within it
	defer d.ws.SetReadDeadline(time.Time{})
	var g got
	if err := d.ws.ReadJSON(&g); err == nil {
		t.Fatalf("%s: %s arrived while the approval was pending: %+v", what, g.Method, g)
	}
}

// Two desks on one session: the other sees the prompt, the updates and the
// turn's end; the one that prompted gets the response.
func TestTwoDesks(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d1, d2 := dial(t, hs), dial(t, hs)
	d1.init()
	d2.init()
	sid := d1.newSession()
	lid := d2.request("session/load", map[string]any{"sessionId": sid, "cwd": "/tmp", "mcpServers": []any{}})
	d2.until("session/load answer", isResponse(lid))
	id := d1.request("session/prompt", prompt(sid, "hello"))
	d1.until("prompt answer", isResponse(id))
	_, seen := d2.until("the turn's end", isMethod(notePromptDone))
	var texts []string
	for _, g := range seen {
		texts = append(texts, g.Method+" "+chunkText(g))
	}
	want := "session/update user_message_chunk:hello|" + notePromptStarted + " :|session/update agent_message_chunk:hi"
	if strings.Join(texts, "|") != want {
		t.Fatalf("the other desk saw\n%s\nwant\n%s", strings.Join(texts, "|"), want)
	}
}

func TestAgentExit(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d := dial(t, hs)
	d.init()
	sid := d.newSession()
	id := d.request("session/prompt", prompt(sid, "exit"))
	g, _ := d.until("prompt answer", isResponse(id))
	if g.Error == nil {
		t.Fatalf("a prompt the agent died on: %s", g.Result)
	}
	// Sent once the gateway has let the process go (agent.go's exited).
	d.until("agent_exited", isMethod(noteAgentExited))
	// The next initialize starts it again.
	d2 := dial(t, hs)
	d2.init()
	d2.newSession()
}

func TestAgentsList(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	req, _ := http.NewRequest("GET", hs.URL+"/agents", nil)
	req.Header.Set("Authorization", "Bearer tok")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var out struct {
		RFDRevision string      `json:"rfdRevision"`
		Agents      []AgentInfo `json:"agents"`
	}
	if err := json.NewDecoder(r.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.RFDRevision != RFDRevision || len(out.Agents) != 1 || out.Agents[0].Name != "fake" || out.Agents[0].Running {
		t.Fatalf("/agents: %+v", out)
	}
}

func TestLoadConfig(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := dir + "/agents.json"
	if c, err := LoadConfig(p); err != nil || len(c.Agents) != 0 {
		t.Fatalf("missing file: %v %v", c, err)
	}
	_ = os.WriteFile(p, []byte(`{"agent_servers":{"dun":{"command":"dun","args":["acp"]},"bad name":{"command":"x"}}}`), 0o600)
	if _, err := LoadConfig(p); err == nil || !strings.Contains(err.Error(), "bad name") {
		t.Fatalf("a bad name: %v", err)
	}
	_ = os.WriteFile(p, []byte(`{"agent_servers":{"dun":{"command":"dun","args":["acp"]}}}`), 0o600)
	c, err := LoadConfig(p)
	if err != nil || c.Agents["dun"].Args[0] != "acp" {
		t.Fatalf("%v %v", c, err)
	}
	tok, err := LoadOrCreateToken(dir)
	if err != nil || len(tok) < 40 {
		t.Fatalf("token: %q %v", tok, err)
	}
	if again, _ := LoadOrCreateToken(dir); again != tok {
		t.Fatal("the token changed")
	}
	if fi, _ := os.Stat(dir + "/token"); fi.Mode().Perm() != 0o600 {
		t.Fatalf("token mode %v", fi.Mode())
	}
}

func TestAgentDiesAtStart(t *testing.T) {
	t.Parallel()
	exe, _ := os.Executable()
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Env: map[string]string{fakeAgentEnv: "die"}}}}, "tok", t.Logf)
	hs := httptest.NewServer(s)
	defer func() { hs.Close(); s.Close() }()
	for i := 0; i < 2; i++ { // and again: a failed start is tried afresh
		d := dial(t, hs)
		id := d.request("initialize", map[string]any{"protocolVersion": 1})
		g, _ := d.until("initialize answer", isResponse(id))
		if g.Error == nil || !strings.Contains(string(g.Error), "exited") {
			t.Fatalf("try %d: %s %s", i, g.Result, g.Error)
		}
	}
}

// TestRealAgent runs a real agent behind the gateway: initialize and
// session/new, no prompt. Off unless $ACPGW_REAL_AGENT names its command,
// e.g. ACPGW_REAL_AGENT="dun acp". dun acp starts a dund that outlives the
// test, under $DUN_HOME: set it to a scratch home and stop that dund after.
func TestRealAgent(t *testing.T) {
	t.Parallel()
	line := os.Getenv("ACPGW_REAL_AGENT")
	if line == "" {
		t.Skip("set ACPGW_REAL_AGENT to an agent command line, e.g. \"dun acp\"")
	}
	f := strings.Fields(line)
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: f[0], Args: f[1:]}}}, "tok", t.Logf)
	hs := httptest.NewServer(s)
	defer func() { hs.Close(); s.Close() }()
	d := dial(t, hs)
	res := d.init()
	t.Logf("initialize: %.600s", res)
	cwd := t.TempDir()
	id := d.request("session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}})
	g, seen := d.until("session/new answer", isResponse(id))
	if g.Error != nil {
		t.Fatalf("session/new: %s", g.Error)
	}
	t.Logf("session/new: %.400s (%d notifications before it)", g.Result, len(seen))
}

// The installed app's files (docs/dun-acp.md "The desk as an app") are the
// desk's: served without the session cookie (a browser fetches the
// manifest without credentials), the manifest as application/manifest+json
// and revalidated.
func TestDeskAppFiles(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	s.Desk = fstest.MapFS{
		"index.html":           {Data: []byte("<desk>")},
		"manifest.webmanifest": {Data: []byte(`{"name":"dun"}`)},
		"icon-192.png":         {Data: []byte("\x89PNG\r\n\x1a\n")},
		"sw.js":                {Data: []byte("self.onpush=0")},
	}
	for _, c := range []struct{ path, typ, cache, body string }{
		{"/manifest.webmanifest", "application/manifest+json", "no-cache", `{"name":"dun"}`},
		{"/icon-192.png", "image/png", "", "\x89PNG\r\n\x1a\n"},
		{"/", "text/html; charset=utf-8", "no-cache", "<desk>"},
		{"/sw.js", "text/javascript; charset=utf-8", "no-cache", "self.onpush=0"},
	} {
		r, err := http.Get(hs.URL + c.path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != 200 || string(b) != c.body || r.Header.Get("Content-Type") != c.typ || r.Header.Get("Cache-Control") != c.cache {
			t.Fatalf("%s: %d %q type %q cache %q", c.path, r.StatusCode, b, r.Header.Get("Content-Type"), r.Header.Get("Cache-Control"))
		}
	}
}

// A POST to a path the gateway does not route is 404, not the desk
// files' 405: a newer desk reads a 404 as an absent route and uses an
// older one (Carl 2026-12-28: Approve printed "GET").
func TestDeskFilesRefuseAPostAs404(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	s.Desk = fstest.MapFS{"index.html": {Data: []byte("<desk>")}}
	r, err := http.Post(hs.URL+"/no/such/route", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("POST to an unrouted path: %d, want 404", r.StatusCode)
	}
}

// The gateway never serves a Related Origin Requests list
// (/.well-known/webauthn): one would let another origin use its desk's
// rpId (docs/desk-integrity.md). Not even from a --desk directory that
// holds one, and not as the desk's page by fallback.
func TestDeskServesNoWebAuthnOriginList(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	s.Desk = fstest.MapFS{
		"index.html":               {Data: []byte("<desk>")},
		".well-known/webauthn":     {Data: []byte(`{"origins":["https://evil.example"]}`)},
		".well-known/security.txt": {Data: []byte("Contact: x")},
	}
	for _, c := range []struct {
		path string
		code int
	}{
		{"/.well-known/webauthn", 404},
		{"/.well-known/./webauthn", 404},
		{"/.well-known/x/../webauthn", 404},
		{"/.well-known/other", 404}, // not the desk's page
		{"/.well-known/", 404},
		{"/.well-known/security.txt", 200}, // a file there is still served
	} {
		r, err := http.Get(hs.URL + c.path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != c.code || strings.Contains(string(b), "origins") {
			t.Fatalf("%s: %d %q", c.path, r.StatusCode, b)
		}
	}
}

func TestLoginDesksAndFiles(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	s.Desk = fstest.MapFS{"index.html": {Data: []byte("<desk>")}, "assets/a.js": {Data: []byte("js")}}
	get := func(path string, cookie *http.Cookie) (int, string) {
		req, _ := http.NewRequest("GET", hs.URL+path, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	if c, b := get("/some/route", nil); c != 200 || b != "<desk>" {
		t.Fatalf("a desk route: %d %q", c, b)
	}
	if c, b := get("/assets/a.js", nil); c != 200 || b != "js" {
		t.Fatalf("an asset: %d %q", c, b)
	}
	if r, _ := http.Post(hs.URL+"/login", "text/plain", strings.NewReader("nope")); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a wrong token: %d", r.StatusCode)
	}
	r, err := http.Post(hs.URL+"/login", "application/x-www-form-urlencoded", strings.NewReader("token=tok"))
	if err != nil || r.StatusCode != http.StatusNoContent || len(r.Cookies()) != 1 || !r.Cookies()[0].HttpOnly {
		t.Fatalf("login: %v %+v", err, r)
	}
	ck := r.Cookies()[0]
	if c, _ := get("/desks", nil); c != http.StatusUnauthorized {
		t.Fatalf("/desks without the cookie: %d", c)
	}
	req, _ := http.NewRequest("PUT", hs.URL+"/desks/Main", strings.NewReader(`{"tree":1}`))
	req.AddCookie(ck)
	if r, err := http.DefaultClient.Do(req); err != nil || r.StatusCode != http.StatusNoContent {
		t.Fatalf("put: %v %+v", err, r)
	}
	if c, b := get("/desks/Main", ck); c != 200 || b != `{"tree":1}` {
		t.Fatalf("get: %d %q", c, b)
	}
	if c, b := get("/desks", ck); c != 200 || strings.TrimSpace(b) != `["Main"]` {
		t.Fatalf("list: %d %q", c, b)
	}
	if c, _ := get("/desks/..%2Fx", ck); c != http.StatusBadRequest {
		t.Fatalf("a bad name: %d", c)
	}
}
