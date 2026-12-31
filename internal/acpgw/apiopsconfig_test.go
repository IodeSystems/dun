package acpgw

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The MCP mutations write what PUT and DELETE /mcp/<scope> write; their
// refusals are the routes', status and words.
func TestMCPOpsEqualTheirRoutes(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	const setDoc = `mutation($b: dun_McpScopeArgsInput!) { dun { v1 { %s(body: $b) { saved } } } }`
	set := func(op string, b map[string]any) (int, string) {
		return opCode(t, hs, strings.Replace(setDoc, "%s", op, 1), map[string]any{"b": b})
	}
	srv := map[string]any{"id": "echo", "command": "echo", "headers": map[string]any{"X-A": "1"}}
	if c, msg := set("setMCPGlobal", map[string]any{"servers": []any{srv}, "rules": "be terse"}); c != 200 {
		t.Fatalf("setMCPGlobal: %d %s", c, msg)
	}
	g, _ := s.mcpStore.global()
	if g == nil || len(g.Servers) != 1 || g.Servers[0].ID != "echo" || g.Servers[0].Headers["X-A"] != "1" || g.Rules != "be terse" {
		t.Fatalf("global: %+v", g)
	}
	dir := t.TempDir()
	if c, msg := set("setMCPProject", map[string]any{"path": dir, "rules": "in this folder"}); c != 200 {
		t.Fatalf("setMCPProject: %d %s", c, msg)
	}
	if p, _ := s.mcpStore.project(dir); p == nil || p.Rules != "in this folder" {
		t.Fatalf("project: %+v", p)
	}
	if c, msg := opCode(t, hs, `mutation($b: dun_ProjectArgsInput!) { dun { v1 { clearMCPProject(body: $b) { saved } } } }`, map[string]any{"b": map[string]any{"path": dir}}); c != 200 {
		t.Fatalf("clearMCPProject: %d %s", c, msg)
	}
	if p, _ := s.mcpStore.project(dir); p != nil {
		t.Fatalf("cleared: %+v", p)
	}
	for _, c := range []struct {
		op, route string
		b         map[string]any
	}{
		{"setMCPProject", "/mcp/project?path=rel", map[string]any{"path": "rel"}},
		{"setMCPSession", "/mcp/session?agent=nope&session=s", map[string]any{"agent": "nope", "session": "s"}},
		{"setMCPGlobal", "/mcp/global", map[string]any{"servers": []any{map[string]any{"id": "bad name!", "command": "x"}}}},
	} {
		body := map[string]any{}
		if sv, ok := c.b["servers"]; ok {
			body["servers"] = sv
		}
		rb, _ := json.Marshal(body)
		rc, rmsg := routePost(t, hs, "PUT", c.route, string(rb))
		if oc, omsg := set(c.op, c.b); oc != rc || omsg != rmsg || rc != http.StatusBadRequest {
			t.Fatalf("%s %v: op %d %q, route %d %q", c.op, c.b, oc, omsg, rc, rmsg)
		}
	}
}

const projectDoc = `mutation($b: dun_ProjectArgsInput!) { dun { v1 { %s(body: $b) { host home projects stored allowOutsideHome } } } }`

// markProject, unmarkProject, setProjectStatus and newSubproject do what
// POST /projects/<act> does; the tree comes as JSON; refusals are the
// routes'.
func TestProjectOpsEqualTheirRoutes(t *testing.T) {
	_, hs, home := projectsServer(t)
	work, other := filepath.Join(home, "work"), t.TempDir()
	mkdirs(t, work)
	pop := func(name string, b map[string]any) (json.RawMessage, string, int) {
		return op(t, hs, strings.Replace(projectDoc, "%s", name, 1), map[string]any{"b": b}, name)
	}
	v, msg, c := pop("markProject", map[string]any{"path": work})
	if c != 200 {
		t.Fatalf("markProject: %d %s", c, msg)
	}
	code, route := projectCall(t, hs, "GET", "/projects", nil)
	if code != 200 {
		t.Fatalf("/projects: %d %s", code, route)
	}
	sameJSON(t, "markProject", route, v)
	for _, p := range []string{work, other, home, "rel/x"} { // twice, outside the home, the home, relative
		rc, rmsg := projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": p})
		if _, omsg, oc := pop("markProject", map[string]any{"path": p}); oc != rc || omsg != strings.TrimSpace(string(rmsg)) || rc == 200 {
			t.Fatalf("markProject %s: op %d %q, route %d %q", p, oc, omsg, rc, rmsg)
		}
	}
	res := mustOp(t, hs, `mutation($b: dun_SubprojectReqInput!) { dun { v1 { newSubproject(body: $b) { path slug title sessionId node { path status } } } } }`,
		map[string]any{"b": map[string]any{"parent": work, "prompt": "echo hello there", "start": false}}, "newSubproject")
	var r subprojectRes
	if err := json.Unmarshal(res, &r); err != nil || r.Slug != "echo-hello-there" || r.Path != filepath.Join(work, "echo-hello-there") || r.SessionID != "" || r.Node == nil || r.Node.Status != statusActive {
		t.Fatalf("newSubproject: %v %s", err, res)
	}
	if _, err := os.Stat(r.Path); err != nil {
		t.Fatalf("its folder: %v", err)
	}
	if _, msg, c := op(t, hs, `mutation($b: dun_SubprojectReqInput!) { dun { v1 { newSubproject(body: $b) { slug } } } }`,
		map[string]any{"b": map[string]any{"parent": home, "prompt": "x"}}, "newSubproject"); c != http.StatusForbidden {
		t.Fatalf("newSubproject under no project: %d %s", c, msg)
	}
	if _, msg, c := pop("setProjectStatus", map[string]any{"path": r.Path, "action": "done"}); c != 200 {
		t.Fatalf("setProjectStatus: %d %s", c, msg)
	}
	if _, msg, c := pop("unmarkProject", map[string]any{"path": work}); c != 200 {
		t.Fatalf("unmarkProject: %d %s", c, msg)
	}
	if tr := projectTree(t, hs); len(tr) != 1 || tr[0].Path != r.Path {
		t.Fatalf("after unmark: %+v", tr)
	}
}

const shareUseDoc = `mutation($b: dun_ShareUseReqInput!) { dun { v1 { %s(body: $b) { id kind host name scope path agent session mode on } } } }`

// useShare and stopShare do what PUT and DELETE /shares/use do.
func TestShareUseOpsEqualTheirRoutes(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	_, _ = fakeShareDund(t, s)
	use := func(name string, b map[string]any) (json.RawMessage, string, int) {
		return op(t, hs, strings.Replace(shareUseDoc, "%s", name, 1), map[string]any{"b": b}, name)
	}
	b := map[string]any{"kind": "mcp", "id": "desktop:jira", "scope": useFolder, "path": "/src/horizon", "mode": modeInline}
	v, msg, c := use("useShare", b)
	if c != 200 {
		t.Fatalf("useShare: %d %s", c, msg)
	}
	rb, _ := json.Marshal(b)
	if st, body := shareReq(t, hs, http.MethodPut, "/shares/use", json.RawMessage(rb)); st != 200 {
		t.Fatalf("PUT /shares/use: %d %s", st, body)
	} else {
		sameJSON(t, "useShare", []byte(body), v)
	}
	if pr, _ := s.mcpStore.project("/src/horizon"); pr == nil || len(pr.Servers) != 1 || pr.Servers[0].Via != ViaInline {
		t.Fatalf("the folder's file: %+v", pr)
	}
	if _, msg, c := use("stopShare", b); c != 200 {
		t.Fatalf("stopShare: %d %s", c, msg)
	}
	if pr, _ := s.mcpStore.project("/src/horizon"); pr != nil {
		t.Fatalf("stopped: %+v", pr)
	}
	if v, msg, c := use("useShare", map[string]any{"kind": "provider", "id": "desktop:corrallm"}); c != 200 || !strings.Contains(string(v), `"on":true`) {
		t.Fatalf("useShare a provider, no scope: %d %s %s", c, msg, v)
	}
	for _, bad := range []map[string]any{
		{"kind": "provider", "id": "desktop:corrallm", "scope": useFolder},
		{"kind": "nope", "id": "desktop:x"},
		{"kind": "mcp", "id": "nohost"},
		{"kind": "mcp", "id": "desktop:x", "scope": useHost, "mode": "nope"},
	} {
		rb, _ := json.Marshal(bad)
		rc, rmsg := shareReq(t, hs, http.MethodPut, "/shares/use", json.RawMessage(rb))
		if _, omsg, oc := use("useShare", bad); oc != rc || omsg != strings.TrimSpace(rmsg) || rc != http.StatusBadRequest {
			t.Fatalf("useShare %v: op %d %q, route %d %q", bad, oc, omsg, rc, rmsg)
		}
	}
}

// subscribePush and unsubscribePush keep and drop what POST and DELETE
// /push/subscriptions do.
func TestPushOpsEqualTheirRoutes(t *testing.T) {
	t.Parallel()
	// The home before the server: its cleanup (Close, which waits for the
	// push loop that subscribePush starts) runs before the home's removal.
	home := t.TempDir()
	s, hs := newTestServer(t)
	s.Home = home
	ps := newTestPushService(t)
	var b map[string]any
	_ = json.Unmarshal([]byte(ps.body("/a", "box", true)), &b)
	sub := `mutation($b: dun_PushSubArgsInput!) { dun { v1 { subscribePush(body: $b) { saved } } } }`
	if c, msg := opCode(t, hs, sub, map[string]any{"b": b}); c != 200 {
		t.Fatalf("subscribePush: %d %s", c, msg)
	}
	read := func() []pushSubRec {
		raw, _ := os.ReadFile(filepath.Join(s.Home, "push", "subscriptions.json"))
		var subs []pushSubRec
		_ = json.Unmarshal(raw, &subs)
		return subs
	}
	if subs := read(); len(subs) != 1 || subs[0].Endpoint != ps.srv.URL+"/a" || subs[0].Host != "box" || !subs[0].Titles {
		t.Fatalf("kept: %+v", subs)
	}
	for _, bad := range []string{`{"endpoint":"http://x/y"}`, strings.Replace(ps.body("/a", "box", false), `"host":"box"`, `"host":"../x"`, 1)} {
		rc, rmsg := pushReq(t, hs, "POST", "/push/subscriptions", bad, true)
		var bb map[string]any
		_ = json.Unmarshal([]byte(bad), &bb)
		if oc, omsg := opCode(t, hs, sub, map[string]any{"b": bb}); oc != rc || omsg != strings.TrimSpace(rmsg) || rc != http.StatusBadRequest {
			t.Fatalf("subscribePush %s: op %d %q, route %d %q", bad, oc, omsg, rc, rmsg)
		}
	}
	if c, msg := opCode(t, hs, `mutation($b: dun_PushSubArgsInput!) { dun { v1 { unsubscribePush(body: $b) { saved } } } }`, map[string]any{"b": map[string]any{"endpoint": ps.srv.URL + "/a"}}); c != 200 {
		t.Fatalf("unsubscribePush: %d %s", c, msg)
	}
	if subs := read(); len(subs) != 0 {
		t.Fatalf("dropped: %+v", subs)
	}
}

const bindDoc = `mutation($b: dun_ArtifactBindArgsInput!) { dun { v1 { bindArtifactChat(body: $b) { parent session agent file version message content } } } }`

// bindArtifactChat binds what POST /artifacts/chat binds, the next child
// number either path; refusals are the route's.
func TestArtifactChatOpEqualsItsRoute(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	doc := filepath.Join(base, "linked.md")
	if err := os.WriteFile(doc, []byte("# Linked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v := mustOp(t, hs, bindDoc, map[string]any{"b": map[string]any{"parent": "sess-1", "path": doc, "message": "what?"}}, "bindArtifactChat")
	var a struct {
		Session, Agent, Content, Message string
	}
	if err := json.Unmarshal(v, &a); err != nil || a.Session != "sess-1.1" || a.Agent != "1" || a.Content != "# Linked\n" || a.Message != "what?" {
		t.Fatalf("bindArtifactChat: %v %s", err, v)
	}
	if c, out := call(t, hs, http.MethodPost, "/artifacts/chat", map[string]any{"parent": "sess-1", "path": doc}); c != http.StatusCreated || out["session"] != "sess-1.2" {
		t.Fatalf("the route after the op: %d %v", c, out)
	}
	for _, bad := range []map[string]any{{"parent": "", "path": doc}, {"parent": "sess-1.1", "path": doc}, {"parent": "sess-1", "path": filepath.Join(base, "missing.md")}, {"parent": "sess-1", "path": ""}} {
		rb, _ := json.Marshal(bad)
		rc, rmsg := routePost(t, hs, "POST", "/artifacts/chat", string(rb))
		if oc, omsg := opCode(t, hs, bindDoc, map[string]any{"b": bad}); oc != rc || omsg != rmsg || rc < 400 {
			t.Fatalf("bindArtifactChat %v: op %d %q, route %d %q", bad, oc, omsg, rc, rmsg)
		}
	}
}
