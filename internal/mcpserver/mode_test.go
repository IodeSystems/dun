package mcpserver

import (
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/iodesystems/dun/internal/project"
)

// fixture writes x's switches: on/off/unset at global, a mode (via) at
// the scope given, and a default_via (the removed /mcp default's value,
// which is not read).
type fixture struct {
	global     *bool
	via, viaAt string
	defVia     string
}

// setDefaultVia writes default_via to mcp.json, as the removed /mcp default
// did.
func setDefaultVia(t *testing.T, via string) {
	t.Helper()
	f, err := ReadConfig(UserServersFile())
	if err != nil {
		t.Fatal(err)
	}
	if f == nil {
		f = &ConfigFile{}
	}
	f.DefaultVia = via
	if err := writeUserServers(UserServersFile(), f); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) resolve(t *testing.T) Server {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	spec := Spec{ID: "x", Command: "x-mcp", Autostart: f.global}
	sess := map[string]SessionServer{}
	switch f.viaAt {
	case ScopeGlobal:
		spec.Via = f.via
	case ScopeProject:
		if _, err := UpdateLocalServer(dir, "x", func(s *Spec) { s.Via = f.via }); err != nil {
			t.Fatal(err)
		}
	case ScopeSession:
		sess["x"] = SessionServer{Via: f.via}
	}
	if _, err := PutUserServer(spec); err != nil {
		t.Fatal(err)
	}
	if f.defVia != "" {
		setDefaultVia(t, f.defVia)
	}
	got, err := Resolve(dir, dir, "", nil, sess, nil)
	if err != nil {
		t.Fatal(err)
	}
	return byID(got)["x"]
}

// The mode never decides on or off: every on switch × mode at each scope ×
// default_via resolves the on switch alone; unset global is off. The mode
// is the nearest scope's via: shell scripted, direct direct, unset scripted
// whatever default_via says. A resolved server's Via is "".
func TestResolve_ModeNeverDecidesOn(t *testing.T) {
	for _, g := range []*bool{nil, boolp(true), boolp(false)} {
		for _, defVia := range []string{"", ViaScripted, ViaDirect} {
			wantOn := g != nil && *g
			for _, at := range []string{"", ScopeGlobal, ScopeProject, ScopeSession} {
				for _, via := range []string{"", ViaScripted, ViaDirect} {
					f := fixture{global: g, via: via, viaAt: at, defVia: defVia}
					name := fmt.Sprintf("global=%s def=%q via=%q@%s", tri3(g), defVia, via, at)
					s := f.resolve(t)
					if s.Autostart != wantOn {
						t.Errorf("%s: on %v, want %v", name, s.Autostart, wantOn)
					}
					if s.Via != "" {
						t.Errorf("%s: via %q resolved", name, s.Via)
					}
					wantMode, wantFrom := Scripted, ViaFromDefault
					if via != "" && at != "" {
						wantFrom = at
						if via == ViaDirect {
							wantMode = Direct
						}
					}
					if s.Mode != wantMode || s.Scopes.ViaFrom != wantFrom {
						t.Errorf("%s: mode %q from %q, want %q from %q", name, s.Mode, s.Scopes.ViaFrom, wantMode, wantFrom)
					}
				}
			}
		}
	}
}

func tri3(b *bool) string {
	if b == nil {
		return "unset"
	}
	return OnOffWord(*b)
}

// A config file written by an older dun says "via": "shell" (the value from
// when mcpshell hosted scripted servers): it loads, at every scope, as
// scripted, and "scripted" is read as the same value.
func TestResolve_ViaShellLoadsAsScripted(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(UserServersFile(), []byte(`{"servers":[{"id":"x","command":"x-mcp","via":"shell","autostart":true},{"id":"y","command":"y-mcp","via":"direct"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	writeJSON(t, dir, project.ProjectServersFile, `{"servers":[{"id":"y","via":"shell"}]}`)
	got, err := Resolve(dir, dir, "", nil, map[string]SessionServer{"z": {Via: "shell", Def: &Spec{Command: "z-mcp"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for id, from := range map[string]string{"x": ScopeGlobal, "y": ScopeProject, "z": ScopeSession} {
		if s := byID(got)[id]; s.Mode != Scripted || s.Scopes.ViaFrom != from {
			t.Errorf("%s: mode %q from %q, want scripted from %s", id, s.Mode, s.Scopes.ViaFrom, from)
		}
	}
	if v, err := NormalizeVia("scripted"); err != nil || v != ViaScripted || ViaScripted != "shell" {
		t.Errorf("scripted reads as %q %v; the stored value must stay \"shell\"", v, err)
	}
}

// An agent instance stays agent whatever the mode says.
func TestResolve_AgentNotRewritten(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	if _, err := PutUserServer(Spec{ID: "x", Command: "x-mcp", Autostart: boolp(true), Via: ViaScripted, Instance: InstanceAgent}); err != nil {
		t.Fatal(err)
	}
	got, err := Resolve(dir, dir, "", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := byID(got)["x"]; s.Instance != InstanceAgent {
		t.Errorf("instance %q, want %q", s.Instance, InstanceAgent)
	}
}

// A built-in is scripted by default and may be direct (D4).
func TestResolve_BuiltinDirect(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	if _, err := UpsertUserServer(ServerDocs, func(s *Spec) { s.Via = ViaDirect }); err != nil {
		t.Fatal(err)
	}
	got, err := Resolve(dir, dir, "", DefaultServers(dir, ""), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := byID(got)[ServerDocs]; s.Mode != Direct {
		t.Errorf("%s: %q", ServerDocs, s.Mode)
	}
	if s := byID(got)[ServerStructure]; s.Mode != Scripted {
		t.Errorf("%s: %q", ServerStructure, s.Mode)
	}
	if _, err := UpsertUserServer(ServerDocs, func(s *Spec) { s.Via = ViaScripted }); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(dir, dir, "", DefaultServers(dir, ""), nil, nil); err != nil {
		t.Errorf("refused a scripted built-in: %v", err)
	}
}

// The migration turns on at global, once, each server that was on there only
// for being scripted (its global via, or the default mode); it records that
// it ran, and a second run changes nothing.
func TestMigrateGlobalOn(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	for _, s := range []Spec{
		{ID: "byvia", Command: "a", Via: ViaScripted},
		{ID: "bydefault", Command: "b"},
		{ID: "direct", Command: "c", Via: ViaDirect},
		{ID: "agent", Command: "d", Instance: InstanceAgent}, // the default gives way to agent
		{ID: "off", Command: "e", Via: ViaScripted, Autostart: boolp(false)},
		{ID: "on", Command: "f", Autostart: boolp(true)},
	} {
		if _, err := PutUserServer(s); err != nil {
			t.Fatal(err)
		}
	}
	setDefaultVia(t, ViaScripted)
	dir := t.TempDir()
	on, path, err := MigrateGlobalOn(DefaultServers(dir, ""))
	if err != nil || path == "" {
		t.Fatal(path, err)
	}
	if !reflect.DeepEqual(on, []string{"byvia", "bydefault"}) {
		t.Errorf("migrated %v", on)
	}
	defaultMode, err := Resolve(dir, dir, "", DefaultServers(dir, ""), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Every server keeps the global on it had under the old rule (unset was
	// on for a scripted server): built-ins are not migrated.
	for id, want := range map[string]bool{"byvia": true, "bydefault": true, "direct": false, "agent": false, "off": false, "on": true,
		ServerStructure: false, ServerDocs: false} {
		if byID(defaultMode)[id].Autostart != want {
			t.Errorf("%s: on %v, want %v", id, byID(defaultMode)[id].Autostart, want)
		}
	}
	// Recorded: a server scripted later is not turned on by a second run.
	if _, err := PutUserServer(Spec{ID: "later", Command: "g", Via: ViaScripted}); err != nil {
		t.Fatal(err)
	}
	if on, path, err := MigrateGlobalOn(nil); err != nil || path != "" || len(on) != 0 {
		t.Errorf("second run: %v %q %v", on, path, err)
	}
	f, _ := ReadConfig(UserServersFile())
	if f.Migrated != migration {
		t.Errorf("not recorded: %+v", f)
	}
}

// No mcp.json: the migration still records that it ran.
func TestMigrateGlobalOn_NoFile(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if on, path, err := MigrateGlobalOn(nil); err != nil || path == "" || len(on) != 0 {
		t.Fatalf("%v %q %v", on, path, err)
	}
	if f, _ := ReadConfig(UserServersFile()); f == nil || f.Migrated != migration {
		t.Errorf("%+v", f)
	}
}

// D3, every on scope × instance: on at global, shared (the default),
// session or agent; on at project or session, session (the default; a
// shared there runs as session) or agent. Off, the instance is as set.
func TestResolve_InstanceByOnScope(t *testing.T) {
	for _, onAt := range []string{"", ScopeGlobal, ScopeProject, ScopeSession} {
		for _, inst := range []string{"", InstanceShared, InstanceSession, InstanceAgent} {
			t.Setenv("DUN_HOME", t.TempDir())
			dir := t.TempDir()
			spec := Spec{ID: "x", Command: "x-mcp", Instance: inst}
			sess := map[string]SessionServer{}
			switch onAt {
			case ScopeGlobal:
				spec.Autostart = boolp(true)
			case ScopeProject:
				if _, err := UpdateLocalServer(dir, "x", func(s *Spec) { s.Autostart = boolp(true) }); err != nil {
					t.Fatal(err)
				}
			case ScopeSession:
				sess["x"] = SessionServer{On: boolp(true)}
			}
			if _, err := PutUserServer(spec); err != nil {
				t.Fatal(err)
			}
			got, err := Resolve(dir, dir, "", nil, sess, nil)
			if err != nil {
				t.Fatal(err)
			}
			s := byID(got)["x"]
			want := inst
			switch want {
			case "":
				want = InstanceShared
			case InstanceSession:
				want = InstanceTree // a stored "session" reads as tree (6c)
			}
			local := onAt == ScopeProject || onAt == ScopeSession
			if local && want == InstanceShared {
				want = InstanceTree
			}
			if s.Instance != want {
				t.Errorf("on@%q instance %q: got %q, want %q", onAt, inst, s.Instance, want)
			}
			if InstanceValid(s.Autostart, s.Scopes.OnFrom, InstanceShared) == local {
				t.Errorf("on@%q: shared valid %v", onAt, !local)
			}
		}
	}
}
