package mcpserver

import (
	"testing"
)

// A session's own definition joins the catalog, and wins over a file's of
// the same id; its on switch is the session's.
func TestResolve_SessionDefs(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if _, err := PutServerAt("", ScopeGlobal, Spec{ID: "a", Command: "a-mcp"}); err != nil {
		t.Fatal(err)
	}
	on, off := true, false
	sess := map[string]SessionServer{
		"mine": {Def: &Spec{Command: "mine-mcp", Args: []string{"-x"}}, On: &on},
		"a":    {Def: &Spec{Command: "a2-mcp"}, On: &off},
	}
	all, err := Resolve("", "", "", nil, sess, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Server{}
	for _, s := range all {
		got[s.ID] = s
	}
	if m := got["mine"]; m.Command != "mine-mcp" || len(m.Args) != 1 || !m.Autostart || m.Scopes.OnFrom != ScopeSession {
		t.Errorf("mine %+v", m)
	}
	if a := got["a"]; a.Command != "a2-mcp" || a.Autostart {
		t.Errorf("a %+v", a)
	}
	if (SessionServer{Def: &Spec{}}).Empty() {
		t.Error("a definition alone is not empty")
	}
	if _, err := SetOnAt("", ScopeGlobal, "a", nil); err == nil {
		t.Error("global unset taken")
	}
	if _, err := PutServerAt("", ScopeSession, Spec{ID: "x"}); err == nil {
		t.Error("session scope taken")
	}
	if _, err := RemoveAt("", ScopeGlobal, "nope"); err == nil {
		t.Error("removed a server that is not there")
	}
}
