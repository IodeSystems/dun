package mcpserver

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/project"
)

func boolp(b bool) *bool { return &b }

// raglit's bundled server is not keyed on the workspace; a spec that names
// it is.
func TestWorkspaceKeyed_Builtins(t *testing.T) {
	if workspaceKeyed(Spec{ID: ServerDocs}) || !workspaceKeyed(Spec{ID: "x", Args: []string{"--root", "{{workspace}}"}}) {
		t.Error("raglit not keyed, an arg naming the workspace keyed")
	}
	if !workspaceKeyed(Spec{ID: "x", Env: []string{"ROOT={{workspace}}"}}) {
		t.Error("an env naming the workspace")
	}
}

// The session's switch wins, then the project's, then the global one; unset
// falls through.
func TestResolve_SessionOverProjectOverGlobal(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	if _, err := PutUserServer(Spec{ID: "x", Command: "x-mcp", Autostart: boolp(true)}); err != nil {
		t.Fatal(err)
	}
	get := func(sess map[string]SessionServer) Server {
		t.Helper()
		got, err := Resolve(dir, dir, "", DefaultServers(dir, ""), sess, nil)
		if err != nil {
			t.Fatal(err)
		}
		return byID(got)["x"]
	}
	if s := get(nil); !s.Autostart || s.Scopes.OnFrom != ScopeGlobal {
		t.Fatalf("global: %+v", s.Scopes)
	}
	if _, err := UpdateLocalServer(dir, "x", func(s *Spec) { s.Autostart = boolp(false) }); err != nil {
		t.Fatal(err)
	}
	if s := get(nil); s.Autostart || s.Scopes.OnFrom != ScopeProject {
		t.Fatalf("project: %+v", s.Scopes)
	}
	on := map[string]SessionServer{"x": {On: boolp(true)}}
	if s := get(on); !s.Autostart || s.Scopes.OnFrom != ScopeSession || *s.Scopes.Project {
		t.Fatalf("session: %+v", s.Scopes)
	}
	// Via resolves the same way, independently.
	via := map[string]SessionServer{"x": {Via: ViaScripted}}
	if s := get(via); s.Mode != Scripted || s.Scopes.ViaFrom != ScopeSession || s.Scopes.OnFrom != ScopeProject {
		t.Fatalf("via: %+v %q", s.Scopes, s.Mode)
	}
	// Unset at project: the global value again, and the stub entry is gone.
	if _, err := UpdateLocalServer(dir, "x", func(s *Spec) { s.Autostart = nil }); err != nil {
		t.Fatal(err)
	}
	if s := get(nil); !s.Autostart || s.Scopes.OnFrom != ScopeGlobal || s.Scopes.Project != nil {
		t.Fatalf("unset: %+v", s.Scopes)
	}
	// A repo's dun.json is the project value while the project state is unset.
	writeJSON(t, dir, project.ProjectServersFile, `{"servers":[{"id":"x","autostart":false}]}`)
	if s := get(nil); s.Autostart || s.Scopes.OnFrom != ScopeProject {
		t.Fatalf("dun.json: %+v", s.Scopes)
	}
}

// A tool's switch: session, then project (single tool, then a deny-list),
// then global.
func TestToolState_Scopes(t *testing.T) {
	s := Server{Disable: []string{"g_*"}}
	if on, from, by := s.ToolState("g_a"); on || from != ScopeGlobal || by != "g_*" {
		t.Errorf("global: %v %s %s", on, from, by)
	}
	s.ProjectDisable = []string{}
	if on, from, _ := s.ToolState("g_a"); !on || from != ScopeProject {
		t.Errorf("project list replaces the global one: %v %s", on, from)
	}
	s.ProjectTools = map[string]bool{"g_a": false}
	if on, from, _ := s.ToolState("g_a"); on || from != ScopeProject {
		t.Errorf("project tool: %v %s", on, from)
	}
	s.SessionTools = map[string]bool{"g_a": true}
	if on, from, _ := s.ToolState("g_a"); !on || from != ScopeSession {
		t.Errorf("session tool: %v %s", on, from)
	}
	if g, p, ss := s.ToolScopes("g_a"); g != "off" || p != "off" || ss != "on" {
		t.Errorf("scopes %s %s %s", g, p, ss)
	}
}

// Nothing is migrated, so existing files must mean what they meant: for
// every server, with no session switch, autostart, placement and which tools
// show are what the old one-merge-over-every-layer gave.
func TestResolve_ExistingFilesKeepTheirMeaning(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DUN_HOME", home)
	dir := t.TempDir()
	writeJSON(t, filepath.Dir(UserServersFile()), "mcp.json", `{"servers":[
		{"id":"a","command":"a-mcp","autostart":true,"via":"shell"},
		{"id":"b","command":"b-mcp","autostart":true,"disable":["t1"]},
		{"id":"c","command":"c-mcp"},
		{"id":"e","command":"e-mcp","autostart":true,"disable":["t*"]}]}`)
	writeJSON(t, dir, project.ProjectServersFile, `{"servers":[{"id":"d","command":"d-mcp","autostart":true},{"id":"e","disable":["t2"]}]}`)
	for _, edit := range []struct {
		id string
		f  func(*Spec)
	}{
		{ServerDocs, func(s *Spec) { s.Autostart = boolp(true) }},
		{"b", func(s *Spec) { s.Autostart, s.Disable = boolp(false), []string{} }},
		{"a", func(s *Spec) { s.Via = ViaDirect }},
		{"c", func(s *Spec) { s.Disable = []string{"t2"} }},
	} {
		if _, err := UpdateLocalServer(dir, edit.id, edit.f); err != nil {
			t.Fatal(err)
		}
	}

	// The old resolution: every layer merged in order, last one wins.
	old := map[string]Spec{}
	var order []string
	for _, s := range DefaultServers(dir, "") {
		old[s.ID] = specOf(s)
		order = append(order, s.ID)
	}
	for _, path := range append([]string{UserServersFile()}, serverConfigPaths(dir)...) {
		f, err := ReadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if f == nil {
			continue
		}
		for _, s := range f.Servers {
			if _, ok := old[s.ID]; !ok {
				order = append(order, s.ID)
			}
			old[s.ID] = mergeSpec(old[s.ID], s)
		}
	}

	got, err := LoadServers(dir, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	now := byID(got)
	if len(now) != len(order) {
		t.Fatalf("servers %v, want %v", IDs(got), order)
	}
	for _, id := range order {
		o, n := old[id], now[id]
		mode := Scripted
		if via, _ := NormalizeVia(o.Via); o.Via != "" && via == "" {
			mode = Direct
		}
		if wantOn := o.Autostart != nil && *o.Autostart; n.Autostart != wantOn || n.Mode != mode {
			t.Errorf("%s: on %v mode %q, was on %v mode %q", id, n.Autostart, n.Mode, wantOn, mode)
		}
		for _, tool := range []string{"t1", "t2", "t3", "search_figures", "search"} {
			on, _, _ := n.ToolState(tool)
			if was := HiddenBy(tool, o.Disable) == ""; on != was {
				t.Errorf("%s.%s: on %v, was %v", id, tool, on, was)
			}
		}
	}
}

// An env value that is wholly $NAME is read from dun's environment at start;
// anything else stays as written.
func TestEnvRefs(t *testing.T) {
	t.Setenv("DUNTEST_DSN", "pg://x")
	got := envRefs([]string{"A=$DUNTEST_DSN", "B=${DUNTEST_DSN}", "C=a$DUNTEST_DSN", "D=lit", "E"})
	if want := []string{"A=pg://x", "B=pg://x", "C=a$DUNTEST_DSN", "D=lit", "E"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

// The default mode is read from mcp.json; a server no scope sets a mode for
// takes it, and says so. A scope's value, a built-in, and instance agent all
// The nearest scope that names an index decides it.
func TestEffectiveIndexes_NearestScopeDecides(t *testing.T) {
	sc := Scopes{
		AttachGlobal: []string{"a:x", "own:m"}, DetachSession: []string{"a:x"},
		DetachProject: []string{"own:m"}, AttachSession: []string{"own:m", "b:y"},
	}
	if on := effectiveIndexes(sc, true); !slices.Equal(on, []string{"own:m", "b:y"}) {
		t.Errorf("on: %v", on)
	}
	if off := effectiveIndexes(sc, false); !slices.Equal(off, []string{"a:x"}) {
		t.Errorf("off: %v", off)
	}
}

// Attachments at each scope add up; each is listed with where it is set.
// The session's survive a resume (the .mcp.json sidecar).
func TestResolve_AttachIsTheUnionOfTheScopes(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	if _, err := UpsertUserServer(ServerDocs, func(s *Spec) { s.Attach = []string{"g:one", "both:two"} }); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateLocalServer(dir, ServerDocs, func(s *Spec) { s.Attach = []string{"both:two", "p:three"} }); err != nil {
		t.Fatal(err)
	}
	sessFile := filepath.Join(t.TempDir(), "s.jsonl")
	if _, err := SaveSessionServers(sessFile, map[string]SessionServer{ServerDocs: {Attach: []string{"s:four"}}}); err != nil {
		t.Fatal(err)
	}
	sess := LoadSessionServers(sessFile)
	if !slices.Equal(sess[ServerDocs].Attach, []string{"s:four"}) {
		t.Fatalf("an attach-only session entry is kept: %+v", sess)
	}
	got, err := Resolve(dir, dir, "", DefaultServers(dir, ""), sess, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := byID(got)[ServerDocs]
	if !slices.Equal(s.Attach, []string{"g:one", "both:two", "p:three", "s:four"}) {
		t.Errorf("union: %v", s.Attach)
	}
	if !slices.Equal(s.Scopes.AttachProject, []string{"both:two", "p:three"}) || !slices.Equal(s.Scopes.AttachSession, []string{"s:four"}) {
		t.Errorf("scopes: %+v", s.Scopes)
	}
	// A server another workspace defines, attached here only, is not one.
	if _, err := UpsertUserServer("elsewhere", func(s *Spec) { s.Attach = []string{"x:y"} }); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(dir, dir, "", DefaultServers(dir, ""), nil, nil); err != nil {
		t.Errorf("an attach-only entry is switches only: %v", err)
	}
}

// The instance switch resolves as the mode does: session, then project,
// then global; unset everywhere is shared. A built-in's is fixed.
func TestResolve_Instance(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	if _, err := PutUserServer(Spec{ID: "x", Command: "x-mcp", Autostart: boolp(true)}); err != nil {
		t.Fatal(err)
	}
	get := func(sess map[string]SessionServer) map[string]Server {
		t.Helper()
		got, err := Resolve(dir, dir, "", DefaultServers(dir, ""), sess, nil)
		if err != nil {
			t.Fatal(err)
		}
		return byID(got)
	}
	if s := get(nil)["x"]; s.Instance != InstanceShared || s.Scopes.InstanceFrom != ScopeGlobal {
		t.Fatalf("default: %q from %q", s.Instance, s.Scopes.InstanceFrom)
	}
	if _, err := UpdateLocalServer(dir, "x", func(s *Spec) { s.Instance = InstanceAgent }); err != nil {
		t.Fatal(err)
	}
	if s := get(nil)["x"]; s.Instance != InstanceAgent || s.Scopes.InstanceFrom != ScopeProject {
		t.Fatalf("project: %q from %q", s.Instance, s.Scopes.InstanceFrom)
	}
	sess := map[string]SessionServer{"x": {Instance: InstanceSession}} // its name before 6c: read as tree
	if s := get(sess)["x"]; s.Instance != InstanceTree || s.Scopes.InstanceFrom != ScopeSession || s.Scopes.InstanceProject != InstanceAgent {
		t.Fatalf("session: %q %+v", s.Instance, s.Scopes)
	}
	all := get(nil)
	for id, want := range map[string]string{ServerStructure: InstanceSession, ServerDocs: InstanceShared} {
		if s := all[id]; s.Instance != want || s.Scopes.InstanceFrom != "" {
			t.Errorf("%s: %q from %q, want %q fixed", id, s.Instance, s.Scopes.InstanceFrom, want)
		}
	}
	if _, err := Resolve(dir, dir, "", DefaultServers(dir, ""), map[string]SessionServer{ServerDocs: {Instance: InstanceAgent}}, nil); err == nil || !strings.Contains(err.Error(), "fixed") {
		t.Errorf("a built-in's instance set: %v", err)
	}
	if _, err := NormalizeInstance("thread"); err == nil {
		t.Error("an unknown instance is refused")
	}
}
