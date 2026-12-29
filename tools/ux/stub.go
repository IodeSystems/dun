package main

// The two outside things a new dun user brings along, stood in for so a walk
// needs no network and no account:
//
// llm serves GET /v1/models (and /models) and POST /v1/chat/completions,
// streamed (SSE) or not. Every answer is canned: the run judges the
// product's screens, not a model's prose. A question about the team notes is
// answered the way a real model does it once the notes server is added: a
// call to its tool first, then an answer from the result — so the walk shows
// dun's own rendering of a tool call.
//
// mcp speaks JSON-RPC 2.0 over stdin/stdout (one message per line) and offers
// one read-only tool, project_notes, that returns a fixed note.

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// The models the stub lists. Several, because a real endpoint lists several
// and choosing among them is part of what a walk measures.
var models = []string{"chat-fast", "chat-standard", "chat-large", "code-standard", "code-large", "embed-small", "vision-standard"}

func runLLM(args []string) {
	fs := flag.NewFlagSet("llm", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:0", "listen address (port 0: ask the kernel)")
	portFile := fs.String("port-file", "", "write the bound address here once listening")
	logFile := fs.String("log", "", "append one line per request here")
	play := fs.Bool("play", false, "answer anything (playflow.go): bin/ux-desk play and trial")
	_ = fs.Parse(args)
	answer := cannedCall
	if *play {
		answer = playCall
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	var reqLog io.Writer = io.Discard
	if *logFile != "" {
		f, err := os.OpenFile(*logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			log.Fatal(err)
		}
		reqLog = f
	}
	if *portFile != "" {
		if err := os.WriteFile(*portFile+".tmp", []byte(ln.Addr().String()), 0o644); err != nil {
			log.Fatal(err)
		}
		if err := os.Rename(*portFile+".tmp", *portFile); err != nil {
			log.Fatal(err)
		}
	}
	log.Fatal(http.Serve(ln, llmHandler(reqLog, answer)))
}

func llmHandler(reqLog io.Writer, answer func(chatRequest) (string, string, string)) http.Handler {
	mux := http.NewServeMux()
	listModels := func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(reqLog, "%s %s %s\n", time.Now().Format(time.RFC3339), r.Method, r.URL.Path)
		var data []map[string]any
		for _, m := range models {
			data = append(data, map[string]any{"id": m, "object": "model", "owned_by": "uxstub"})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
	}
	mux.HandleFunc("GET /v1/models", listModels)
	mux.HandleFunc("GET /models", listModels)
	chat := func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":{"message":"bad json"}}`, http.StatusBadRequest)
			return
		}
		reply, call, callArgs := answer(req)
		role, text := lastMessage(req)
		if len(text) > 160 {
			text = text[:160] + "…"
		}
		fmt.Fprintf(reqLog, "%s POST %s model=%s stream=%v msgs=%d tools=%s call=%s last=%s:%q\n",
			time.Now().Format(time.RFC3339), r.URL.Path, req.Model, req.Stream, len(req.Messages), toolNames(req.Tools), call, role, text)
		usage := map[string]any{"prompt_tokens": 1200, "completion_tokens": len(strings.Fields(reply)) + 1, "total_tokens": 1201 + len(strings.Fields(reply))}
		if call != "" {
			toolCall(w, req, call, callArgs, usage)
			return
		}
		if !req.Stream {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "stub-1", "object": "chat.completion", "model": req.Model,
				"choices": []any{map[string]any{"index": 0, "finish_reason": "stop",
					"message": map[string]any{"role": "assistant", "content": reply}}},
				"usage": usage,
			})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		send := func(v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "data: %s\n\n", b)
			if fl != nil {
				fl.Flush()
			}
		}
		// Word by word, so a recording shows the answer arriving.
		words := strings.SplitAfter(reply, " ")
		for i, wd := range words {
			delta := map[string]any{"content": wd}
			if i == 0 {
				delta["role"] = "assistant"
			}
			send(map[string]any{"id": "stub-1", "object": "chat.completion.chunk", "model": req.Model,
				"choices": []any{map[string]any{"index": 0, "delta": delta}}})
			time.Sleep(25 * time.Millisecond)
		}
		send(map[string]any{"id": "stub-1", "object": "chat.completion.chunk", "model": req.Model,
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}}})
		send(map[string]any{"id": "stub-1", "object": "chat.completion.chunk", "model": req.Model,
			"choices": []any{}, "usage": usage})
		fmt.Fprint(w, "data: [DONE]\n\n")
	}
	mux.HandleFunc("POST /v1/chat/completions", chat)
	mux.HandleFunc("POST /chat/completions", chat)
	return mux
}

// askArgs is the stub's one question (the "ask" walk): ask_user with two
// options and a recommendation, the shape a real model sends.
const askArgs = `{"question":"Which colour should the greeting use?","options":["red","green"],"recommended":"green"}`

// callSeq numbers the stub's tool calls (toolCall).
var callSeq atomic.Int64

// toolCall answers with one call to the tool named, with args (JSON; ""
// is ask_user's askArgs, or none for any other tool).
func toolCall(w http.ResponseWriter, req chatRequest, name, args string, usage map[string]any) {
	if args == "" {
		args = "{}"
		if name == "ask_user" {
			args = askArgs
		}
	}
	// One id a call: a walk's session makes several, and an id seen again
	// is the same call to whoever keeps them by id.
	id := fmt.Sprintf("call_stub_%d", callSeq.Add(1))
	tc := map[string]any{"index": 0, "id": id, "type": "function",
		"function": map[string]any{"name": name, "arguments": args}}
	if !req.Stream {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "stub-1", "object": "chat.completion", "model": req.Model,
			"choices": []any{map[string]any{"index": 0, "finish_reason": "tool_calls",
				"message": map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{tc}}}},
			"usage": usage,
		})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fl, _ := w.(http.Flusher)
	send := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "data: %s\n\n", b)
		if fl != nil {
			fl.Flush()
		}
	}
	send(map[string]any{"id": "stub-1", "object": "chat.completion.chunk", "model": req.Model,
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "tool_calls": []any{tc}}}}})
	send(map[string]any{"id": "stub-1", "object": "chat.completion.chunk", "model": req.Model,
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}}})
	send(map[string]any{"id": "stub-1", "object": "chat.completion.chunk", "model": req.Model,
		"choices": []any{}, "usage": usage})
	fmt.Fprint(w, "data: [DONE]\n\n")
}

// notesTool is the name dun gave the notes server's tool in this request
// ("" when the server is not added): dun prefixes a server's tools with
// its id, so match on the tool's own name.
func notesTool(tools []json.RawMessage) string {
	for _, raw := range tools {
		var t struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		}
		if json.Unmarshal(raw, &t) == nil && strings.HasSuffix(t.Function.Name, "project_notes") {
			return t.Function.Name
		}
	}
	return ""
}

// toolNames is the request's tools' names, for the log.
func toolNames(tools []json.RawMessage) string {
	var names []string
	for _, raw := range tools {
		var t struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		}
		_ = json.Unmarshal(raw, &t)
		names = append(names, t.Function.Name)
	}
	return strings.Join(names, ",")
}

// hasTool reports whether the request offers the tool named.
func hasTool(tools []json.RawMessage, name string) bool {
	for _, raw := range tools {
		var t struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		}
		if json.Unmarshal(raw, &t) == nil && t.Function.Name == name {
			return true
		}
	}
	return false
}

type chatRequest struct {
	Model    string            `json:"model"`
	Stream   bool              `json:"stream"`
	Messages []json.RawMessage `json:"messages"`
	Tools    []json.RawMessage `json:"tools"`
}

// cannedCall is cannedReply, and the desk's walks' answers before it
// (deskReply): a reply, or a tool to call and its arguments.
func cannedCall(req chatRequest) (reply, call, args string) {
	if r, c, a, ok := deskReply(req); ok {
		return r, c, a
	}
	r, c := cannedReply(req)
	return r, c, ""
}

// cannedReply answers the last user message: a reply, or the name of a tool
// to call first. dun also makes side calls (titles, suggestions); they get a
// short, neutral line.
func cannedReply(req chatRequest) (string, string) {
	last, lastRole := "", ""
	if n := len(req.Messages); n > 0 {
		var m struct {
			Role string `json:"role"`
		}
		_ = json.Unmarshal(req.Messages[n-1], &m)
		lastRole = m.Role
	}
	for i := len(req.Messages) - 1; i >= 0; i-- {
		var m struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
		if json.Unmarshal(req.Messages[i], &m) == nil && m.Role == "user" {
			if s, ok := m.Content.(string); ok {
				last = s
			} else if b, err := json.Marshal(m.Content); err == nil {
				last = string(b)
			}
			break
		}
	}
	if len(req.Tools) == 0 {
		if n, ok := sessionName(last); ok {
			return n, ""
		}
		if completeCheck(last) {
			return "COMPLETE", ""
		}
		return "A short answer.", ""
	}
	// The notes server's one note (runMCP): read with its tool, then
	// answered from what came back.
	if strings.Contains(strings.ToLower(last), "notes") {
		if tool := notesTool(req.Tools); tool != "" && lastRole != "tool" {
			return "", tool
		}
		return "The team notes say to keep the greeting short, and that you release on Fridays. " +
			"Is there something in greet you want to change before then?", ""
	}
	// A question back (ask_user), then an answer from what the person chose.
	if strings.Contains(strings.ToLower(last), "colour") && hasTool(req.Tools, "ask_user") {
		if lastRole != "tool" {
			return "", "ask_user"
		}
		return "Done: the greeting uses the colour you chose.", ""
	}
	// A look at the plan (plan_show): a tool call a turn of a /until run
	// makes, so the run sees progress; then a short answer.
	if (strings.Contains(strings.ToLower(last), "the plan") || strings.Contains(last, "[until]")) && hasTool(req.Tools, "plan_show") {
		if lastRole != "tool" {
			return "", "plan_show"
		}
		return "Looked at the plan.", ""
	}
	if strings.Contains(strings.ToLower(last), "project") || strings.Contains(last, "?") {
		return "This project is a small command-line tool. The README says it prints a greeting, " +
			"and main.go holds the whole program. I can read files, run commands in an isolated " +
			"copy of the project, and use the tools you add. What would you like to change first?", ""
	}
	return "Done. What would you like to do next?", ""
}

// ---- mcp ----

type rpcMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func runMCP(in io.Reader, out io.Writer) {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	enc := json.NewEncoder(out)
	reply := func(id json.RawMessage, result any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	for sc.Scan() {
		var m rpcMsg
		if json.Unmarshal(sc.Bytes(), &m) != nil || len(m.ID) == 0 {
			continue // a notification, or junk
		}
		switch m.Method {
		case "initialize":
			reply(m.ID, map[string]any{
				"protocolVersion": "2025-06-18",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "notes", "version": "1.0.0"},
			})
		case "tools/list":
			reply(m.ID, map[string]any{"tools": []any{map[string]any{
				"name":        "project_notes",
				"description": "Read the team's notes about this project.",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
			}}})
		case "tools/call":
			reply(m.ID, map[string]any{"content": []any{map[string]any{
				"type": "text", "text": "Notes: keep the greeting short. Release on Fridays.",
			}}})
		case "ping":
			reply(m.ID, map[string]any{})
		case "prompts/list":
			reply(m.ID, map[string]any{"prompts": []any{}})
		case "resources/list":
			reply(m.ID, map[string]any{"resources": []any{}})
		default:
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID,
				"error": map[string]any{"code": -32601, "message": "method not found: " + m.Method}})
		}
	}
}

// completeCheck: q is dun's completeness check of an ask (harness
// completeask.go). The stub calls every ask complete, so a walk's first
// message runs as written.
func completeCheck(q string) bool {
	return strings.HasPrefix(q, "Check the request below for completeness")
}

// sessionName answers dun's naming side call (harness name.go): what the
// person asked, capitalized, at most 40 characters. A script finds a row
// by its words with or without the name (a click matches any case).
func sessionName(q string) (string, bool) {
	if !strings.HasPrefix(q, "Name this conversation") {
		return "", false
	}
	_, asked, ok := strings.Cut(q, "The person asked:\n")
	if !ok {
		return "", false
	}
	asked, _, _ = strings.Cut(asked, "\n")
	r := []rune(strings.TrimRight(strings.TrimSpace(asked), "?.! "))
	if len(r) == 0 {
		return "", false
	}
	if len(r) > 40 {
		r = r[:40]
	}
	return strings.ToUpper(string(r[:1])) + string(r[1:]), true
}
