package acpgw

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// structServer is the structure server a session was offered: its URL and
// its Authorization header ("" none offered).
func structServer(t *testing.T, d *desk, sid string) (endpoint, auth string) {
	t.Helper()
	var params struct {
		MCPServers []struct {
			Name    string `json:"name"`
			URL     string `json:"url"`
			Headers []struct{ Name, Value string }
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(reply(d.promptAll(sid, "opened"))), &params); err != nil {
		t.Fatal(err)
	}
	for _, m := range params.MCPServers {
		if m.Name != structServerName {
			continue
		}
		for _, h := range m.Headers {
			if h.Name == "Authorization" {
				auth = h.Value
			}
		}
		return m.URL, auth
	}
	return "", ""
}

// toolNames are the names in an MCP server's tools/list.
func toolNames(t *testing.T, endpoint, auth string) []string {
	t.Helper()
	code, body, _ := mcpCall(endpoint, auth, "tools/list", nil)
	if code != http.StatusOK {
		t.Fatalf("tools/list: %d %s", code, body)
	}
	var out struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("tools/list: %v: %s", err, body)
	}
	var names []string
	for _, x := range out.Result.Tools {
		names = append(names, x.Name)
	}
	return names
}

// callStruct is one doc_ tool call: the text it returned, and whether it
// was an error.
func callStruct(t *testing.T, endpoint, auth, name string, args map[string]any) (string, bool) {
	t.Helper()
	_, body, _ := mcpCall(endpoint, auth, "tools/call", map[string]any{"name": name, "arguments": args})
	var out struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%s: %v: %s", name, err, body)
	}
	text := ""
	if len(out.Result.Content) > 0 {
		text = out.Result.Content[0].Text
	}
	return text, out.Result.IsError
}

// The mount: an ACP session reaches dun's structure server, with its three
// tools and nothing else of dun's, reading the session's folder and
// refusing what is outside it; the built-in dun server keeps its four
// proposal tools and gains none of these.
func TestSysMCP_StructureTools(t *testing.T) {
	t.Parallel()
	_, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	cwd := t.TempDir()
	notes := "# Notes\n\n## 1 First\nbody of the first\n"
	if err := os.WriteFile(filepath.Join(cwd, "notes.md"), []byte(notes), 0o600); err != nil {
		t.Fatal(err)
	}
	sid := d.newSessionIn(cwd)

	url, auth := structServer(t, d, sid)
	if !strings.HasSuffix(url, structPath) || !strings.HasPrefix(auth, "Bearer ") {
		t.Fatalf("the structure server was not offered: %q %q", url, auth)
	}
	if code, _, _ := mcpCall(url, "Bearer tok", "tools/list", nil); code != http.StatusUnauthorized {
		t.Fatalf("the gateway's token opened it: %d", code)
	}

	// The three tools, and only them.
	names := toolNames(t, url, auth)
	for _, want := range []string{"doc_outline", "doc_read", "doc_edit"} {
		if !contains(names, want) {
			t.Fatalf("%s not among the session's tools: %v", want, names)
		}
	}
	if len(names) != 3 {
		t.Fatalf("the mount serves more than the three tools: %v", names)
	}

	// They read the session's folder, by address.
	text, isErr := callStruct(t, url, auth, "doc_outline", map[string]any{"address": "notes.md"})
	if isErr || !strings.Contains(text, "#Notes.'1 First'") {
		t.Fatalf("doc_outline: %v %s", isErr, text)
	}
	const addr = "notes.md#Notes.'1 First'"
	if text, isErr = callStruct(t, url, auth, "doc_read", map[string]any{"address": addr}); isErr || !strings.Contains(text, "body of the first") {
		t.Fatalf("doc_read: %v %s", isErr, text)
	}
	// An edit of a file in the folder goes through, and the file holds it.
	if text, isErr = callStruct(t, url, auth, "doc_edit", map[string]any{"address": addr,
		"op": "replace", "text": "## 1 First\nedited body"}); isErr || !strings.Contains(text, "edited") {
		t.Fatalf("doc_edit: %v %s", isErr, text)
	}
	b, err := os.ReadFile(filepath.Join(cwd, "notes.md"))
	if err != nil || !strings.Contains(string(b), "edited body") {
		t.Fatalf("the edit did not reach the file: %q %v", b, err)
	}

	// Absence: a path outside the folder is refused, and so is a tool that
	// is not one of the three.
	if text, isErr = callStruct(t, url, auth, "doc_read", map[string]any{"address": "/etc/passwd"}); !isErr || !strings.Contains(text, "outside the root") {
		t.Fatalf("a file outside the folder was read: %v %s", isErr, text)
	}
	if text, isErr = callStruct(t, url, auth, "propose", map[string]any{}); !isErr {
		t.Fatalf("the mount serves propose: %s", text)
	}

	// Absence: the built-in dun server beside it is unchanged — its four
	// proposal tools (propose, proposal_status, revise, withdraw), and none of these three.
	sysURL, sysAuth := sysServer(t, d, sid)
	sys := toolNames(t, sysURL, sysAuth)
	if len(sys) != 4 || !contains(sys, "propose") || !contains(sys, "proposal_status") || !contains(sys, "revise") || !contains(sys, "withdraw") {
		t.Fatalf("the built-in dun server's tools: %v", sys)
	}
	for _, n := range names {
		if contains(sys, n) {
			t.Fatalf("%s is on the built-in dun server too: %v", n, sys)
		}
	}
}
