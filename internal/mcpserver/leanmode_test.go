package mcpserver

import (
	"fmt"
	"reflect"
	"testing"
)

// leanFixture writes x's switches: on/off/unset at global, a mode (via) at
// the scope given, and a default mode.
type leanFixture struct {
	global     *bool
	via, viaAt string
	defVia     string
}

func (f leanFixture) resolve(t *testing.T, lean bool) Server {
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
		if _, err := SetDefaultVia(f.defVia); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ResolveFor(lean, dir, dir, "", nil, sess, nil)
	if err != nil {
		t.Fatal(err)
	}
	return byID(got)["x"]
}

// In lean the mode never decides on or off: every on switch × mode at each
// scope × default mode resolves the on switch alone; unset global is off.
// The mode is the nearest scope's via: shell scripted, direct direct, unset
// scripted whatever default_via says. Nothing is placed in the shell.
func TestResolveLean_ModeNeverDecidesOn(t *testing.T) {
	for _, g := range []*bool{nil, boolp(true), boolp(false)} {
		for _, defVia := range []string{"", ViaShell, ViaDirect} {
			wantOn := g != nil && *g
			for _, at := range []string{"", ScopeGlobal, ScopeProject, ScopeSession} {
				for _, via := range []string{"", ViaShell, ViaDirect} {
					f := leanFixture{global: g, via: via, viaAt: at, defVia: defVia}
					name := fmt.Sprintf("global=%s def=%q via=%q@%s", tri3(g), defVia, via, at)
					s := f.resolve(t, true)
					if s.Autostart != wantOn {
						t.Errorf("%s: on %v, want %v", name, s.Autostart, wantOn)
					}
					if s.Via != "" {
						t.Errorf("%s: via %q in lean", name, s.Via)
					}
					wantMode, wantFrom := LeanScripted, ViaFromDefault
					if via != "" && at != "" {
						wantFrom = at
						if via == ViaDirect {
							wantMode = LeanDirect
						}
					}
					if s.LeanMode != wantMode || s.Scopes.ViaFrom != wantFrom {
						t.Errorf("%s: mode %q from %q, want %q from %q", name, s.LeanMode, s.Scopes.ViaFrom, wantMode, wantFrom)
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

// A legacy resolve has no lean mode.
func TestResolveLegacy_NoLeanMode(t *testing.T) {
	if s := (leanFixture{global: boolp(true), via: ViaDirect, viaAt: ScopeGlobal}).resolve(t, false); s.LeanMode != "" {
		t.Errorf("legacy lean mode %q", s.LeanMode)
	}
}

// In lean an agent instance stays agent whatever the legacy via says (no
// shell, so no agent→session rewrite); in legacy a scripted agent runs as
// session, as before.
func TestResolveLean_AgentNotRewritten(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	if _, err := PutUserServer(Spec{ID: "x", Command: "x-mcp", Autostart: boolp(true), Via: ViaShell, Instance: InstanceAgent}); err != nil {
		t.Fatal(err)
	}
	for lean, want := range map[bool]string{true: InstanceAgent, false: InstanceSession} {
		got, err := ResolveFor(lean, dir, dir, "", nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if s := byID(got)["x"]; s.Instance != want {
			t.Errorf("lean=%v: instance %q, want %q", lean, s.Instance, want)
		}
	}
}

// A built-in is scripted by default in lean and may be direct (D4); a
// built-in's via is refused only in legacy.
func TestResolveLean_BuiltinDirect(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	if _, err := UpsertUserServer(ServerDocs, func(s *Spec) { s.Via = ViaDirect }); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveFor(true, dir, dir, "", DefaultServers(dir, ""), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := byID(got)[ServerDocs]; s.LeanMode != LeanDirect {
		t.Errorf("%s: %q", ServerDocs, s.LeanMode)
	}
	if s := byID(got)[ServerCode]; s.LeanMode != LeanScripted {
		t.Errorf("%s: %q", ServerCode, s.LeanMode)
	}
	if _, err := UpsertUserServer(ServerDocs, func(s *Spec) { s.Via = ViaShell }); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveFor(true, dir, dir, "", DefaultServers(dir, ""), nil, nil); err != nil {
		t.Errorf("lean refused a scripted built-in: %v", err)
	}
	if _, err := ResolveFor(false, dir, dir, "", DefaultServers(dir, ""), nil, nil); err == nil {
		t.Error("legacy took a scripted built-in")
	}
}

// The migration turns on at global, once, each server that was on there only
// for being scripted (its global via, or the default mode); it records that
// it ran, and a second run changes nothing.
func TestMigrateLeanGlobalOn(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	for _, s := range []Spec{
		{ID: "byvia", Command: "a", Via: ViaShell},
		{ID: "bydefault", Command: "b"},
		{ID: "direct", Command: "c", Via: ViaDirect},
		{ID: "agent", Command: "d", Instance: InstanceAgent}, // the default gives way to agent
		{ID: "off", Command: "e", Via: ViaShell, Autostart: boolp(false)},
		{ID: "on", Command: "f", Autostart: boolp(true)},
	} {
		if _, err := PutUserServer(s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := SetDefaultVia(ViaShell); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	legacy, err := ResolveFor(false, dir, dir, "", DefaultServers(dir, ""), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	on, path, err := MigrateLeanGlobalOn(DefaultServers(dir, ""))
	if err != nil || path == "" {
		t.Fatal(path, err)
	}
	if !reflect.DeepEqual(on, []string{"byvia", "bydefault"}) {
		t.Errorf("migrated %v", on)
	}
	lean, err := ResolveFor(true, dir, dir, "", DefaultServers(dir, ""), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Every server keeps the global on it had (built-ins are not migrated:
	// their global default is an explicit value already).
	for id, s := range byID(legacy) {
		if id == ServerShell {
			continue
		}
		if byID(lean)[id].Autostart != s.Autostart {
			t.Errorf("%s: lean on %v, legacy on %v", id, byID(lean)[id].Autostart, s.Autostart)
		}
	}
	// Recorded: a server scripted later is not turned on by a second run.
	if _, err := PutUserServer(Spec{ID: "later", Command: "g", Via: ViaShell}); err != nil {
		t.Fatal(err)
	}
	if on, path, err := MigrateLeanGlobalOn(nil); err != nil || path != "" || len(on) != 0 {
		t.Errorf("second run: %v %q %v", on, path, err)
	}
	f, _ := ReadConfig(UserServersFile())
	if f.LeanMigrated != leanMigration {
		t.Errorf("not recorded: %+v", f)
	}
}

// No mcp.json: the migration still records that it ran.
func TestMigrateLeanGlobalOn_NoFile(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if on, path, err := MigrateLeanGlobalOn(nil); err != nil || path == "" || len(on) != 0 {
		t.Fatalf("%v %q %v", on, path, err)
	}
	if f, _ := ReadConfig(UserServersFile()); f == nil || f.LeanMigrated != leanMigration {
		t.Errorf("%+v", f)
	}
}

// D3, every on scope × instance: on at global, shared (the default),
// session or agent; on at project or session, session (the default; a
// shared there runs as session) or agent. Off, the instance is as set.
func TestResolveLean_InstanceByOnScope(t *testing.T) {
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
			got, err := ResolveFor(true, dir, dir, "", nil, sess, nil)
			if err != nil {
				t.Fatal(err)
			}
			s := byID(got)["x"]
			want := inst
			if want == "" {
				want = InstanceShared
			}
			local := onAt == ScopeProject || onAt == ScopeSession
			if local && want == InstanceShared {
				want = InstanceSession
			}
			if s.Instance != want {
				t.Errorf("on@%q instance %q: got %q, want %q", onAt, inst, s.Instance, want)
			}
			if LeanInstanceValid(s.Autostart, s.Scopes.OnFrom, InstanceShared) == local {
				t.Errorf("on@%q: shared valid %v", onAt, !local)
			}
			// Legacy is unchanged: shared stays shared.
			legacy, _ := ResolveFor(false, dir, dir, "", nil, sess, nil)
			if l := byID(legacy)["x"]; inst == "" && l.Instance != InstanceShared {
				t.Errorf("legacy on@%q: %q", onAt, l.Instance)
			}
		}
	}
}
