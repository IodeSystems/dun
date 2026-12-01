package harness

// What dun does with raglit and poly-lsp-mcp, pinned end to end through the
// harness: the server is started by its id, and what dun asks of it (the CLI
// runs, the tool calls, the env it is started with) is read back from the fake
// (fakebin_test.go). These pass unchanged however that wiring is expressed.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// startFakeRaglit starts a harness on ws whose raglit is the fake, with the
// serve args dun gives the real one, plus any other servers. It returns the
// harness, the fake's log and the hits file its search answers from.
func startFakeRaglit(t *testing.T, ws string, start bool, others ...mcpserver.Server) (*Harness, string, string) {
	t.Helper()
	return startFakeRaglitRag(t, ws, start, nil, others...)
}

// startFakeRaglitRag is startFakeRaglit with a RagLink for the memory notes.
func startFakeRaglitRag(t *testing.T, ws string, start bool, rag RagLink, others ...mcpserver.Server) (*Harness, string, string) {
	t.Helper()
	hits := filepath.Join(t.TempDir(), "hits.json")
	cmd, logPath := fakeBin(t, "raglit", "raglit", fakeHitsEnv+"="+hits)
	servers := append([]mcpserver.Server{{ID: mcpserver.ServerDocs, Command: cmd, Timeout: 20,
		Args: []string{"serve", "--project", mcpserver.RaglitProject(ws), "--index", mcpserver.RaglitIndex(ws)}}}, others...)
	h, err := Start(context.Background(), Config{Workspace: ws, Servers: servers, Rag: rag})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	if start {
		if err := h.StartServer(context.Background(), mcpserver.ServerDocs); err != nil {
			t.Fatal(err)
		}
	}
	return h, logPath, hits
}

// logHas waits for a line of the fake's log that starts with prefix and
// contains every one of parts, and returns it.
func logHas(t *testing.T, logPath, prefix string, parts ...string) string {
	t.Helper()
	var found string
	deadline := time.Now().Add(10 * time.Second)
	for found == "" {
		for _, l := range fakeLog(logPath) {
			if strings.HasPrefix(l, prefix) && containsAll(l, parts) {
				found = l
			}
		}
		if found == "" {
			if time.Now().After(deadline) {
				t.Fatalf("no %q line with %q in the log:\n%s", prefix, parts, strings.Join(fakeLog(logPath), "\n"))
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	return found
}

func containsAll(s string, parts []string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

func writeHits(t *testing.T, path string, ids ...string) {
	t.Helper()
	var hits []map[string]any
	for _, id := range ids {
		hits = append(hits, map[string]any{"doc_id": id, "title": filepath.Base(id), "score": 1.0, "snippet": "a fragment"})
	}
	b, _ := json.Marshal(hits)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// surfaceOnce appends a user message and runs the preparer the turn would,
// returning the aside it appended ("" for none).
func surfaceOnce(t *testing.T, h *Harness, text string) string {
	t.Helper()
	if h.docsPrep == nil {
		t.Fatal("no proactive search is armed")
	}
	ctx := context.Background()
	before := len(h.store.docsEntries())
	if err := h.store.Append(ctx, h.Session.SessionID, agent.Entry{Kind: agent.KindUser, Content: text, CreatedAt: time.Now().UnixNano()}); err != nil {
		t.Fatal(err)
	}
	if err := h.Session.Preparer.PrepareNotifications(ctx, h.Session.SessionID); err != nil {
		t.Fatal(err)
	}
	es := h.store.docsEntries()
	if len(es) == before {
		return ""
	}
	return es[len(es)-1]
}

func callTool(t *testing.T, h *Harness, name string, args map[string]any) string {
	t.Helper()
	b, _ := json.Marshal(args)
	var tc llm.ToolCall
	tc.Function.Name, tc.Function.Arguments = name, string(b)
	out, err := h.Session.Dispatch(context.Background(), tc)
	if err != nil {
		t.Fatal(err)
	}
	return out.Text
}

func modelToolNames(h *Harness) []string {
	var out []string
	for _, td := range h.Session.Tools {
		out = append(out, td.Function.Name)
	}
	return out
}

// Starting raglit indexes the workspace into the serve command's project and
// index, and the summary is the server's to show.
func TestRaglitStart_IngestsTheWorkspace(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := t.TempDir()
	writeRule(t, filepath.Join(ws, "README.md"), "the zebra cluster")
	h, logPath, _ := startFakeRaglit(t, ws, true)
	logHas(t, logPath, "raglit ingest --project "+mcpserver.RaglitProject(ws)+" --index "+mcpserver.RaglitIndex(ws)+" --now", "README.md")
	st, _ := serverState(h, mcpserver.ServerDocs)
	if !st.Running || st.Ingest == "" {
		t.Errorf("raglit should be up and carry its ingest summary: %+v", st)
	}
	if st, _ := serverState(h, mcpserver.ServerDocs); st.ID != mcpserver.ServerDocs {
		t.Fatal("raglit is not listed")
	}
}

// fakeDocsMCP is a Streamable HTTP MCP server with one tool and two text
// resources.
func fakeDocsMCP(t *testing.T) *httptest.Server {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				URI string `json:"uri"`
			} `json:"params"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &msg)
		if len(msg.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch msg.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}, "resources": map[string]any{}}}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{"name": "lookup", "description": "look up"}}}
		case "resources/list":
			result = map[string]any{"resources": []map[string]any{
				{"uri": "docs://runbook", "name": "Runbook", "mimeType": "text/markdown"},
				{"uri": "docs://api", "name": "API", "mimeType": "text/markdown"}}}
		case "resources/read":
			result = map[string]any{"contents": []map[string]any{{"uri": msg.Params.URI, "mimeType": "text/markdown", "text": "text of " + msg.Params.URI}}}
		default:
			result = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
		fmt.Fprint(w, string(out))
	}))
	t.Cleanup(ts.Close)
	return ts
}

// /mcp refresh (and /mcp add after it starts the server) copies a server's
// text resources to files and ingests them into index mcp-<id> of raglit's
// store — through the raglit CLI, so raglit need not be running.
func TestRaglit_MCPDocsRefreshIngestsIntoTheServersIndex(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := t.TempDir()
	ts := fakeDocsMCP(t)
	h, logPath, _ := startFakeRaglit(t, ws, false, mcpserver.Server{ID: "corp", URL: ts.URL, Timeout: 10})
	if err := h.StartServer(context.Background(), "corp"); err != nil {
		t.Fatal(err)
	}
	msg, err := h.SyncMCPDocs(context.Background(), "corp")
	if err != nil || !strings.Contains(msg, "2 indexed") || !strings.Contains(msg, "index mcp-corp") {
		t.Fatalf("sync: %q %v", msg, err)
	}
	logHas(t, logPath, "raglit ingest --project "+mcpserver.RaglitProject(ws)+" --index mcp-corp --now", mcpDocsDir("corp"))
}
