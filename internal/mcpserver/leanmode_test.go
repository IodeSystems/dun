package mcpserver

import (
	"fmt"
	"reflect"
	"testing"
)

// leanFixture writes x's global, project and session switches: on/off/unset
// at global, a legacy via and a lean mode at the scope given, and a default
// mode.
type leanFixture struct {
	global       *bool
	via, defVia  string
	mode, modeAt string
}

func (f leanFixture) resolve(t *testing.T, lean bool) Server {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	spec := Spec{ID: "x", Command: "x-mcp", Autostart: f.global, Via: f.via}
	sess := map[string]SessionServer{}
	switch f.modeAt {
	case ScopeGlobal:
		spec.LeanMode = f.mode
	case ScopeProject:
		if _, err := UpdateLocalServer(dir, "x", func(s *Spec) { s.LeanMode = f.mode }); err != nil {
			t.Fatal(err)
		}
	case ScopeSession:
		sess["x"] = SessionServer{LeanMode: f.mode}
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

// In lean the mode never decides on or off: every on switch × legacy via ×
// default mode × lean mode at each scope resolves the on switch the mode
// does not change; unset global is off. The mode resolves at the nearest
// scope, scripted by default, and nothing is placed in the shell.
func TestResolveLean_ModeNeverDecidesOn(t *testing.T) {
	for _, g := range []*bool{nil, boolp(true), boolp(false)} {
		for _, via := range []string{"", ViaDirect, ViaShell} {
			for _, defVia := range []string{"", ViaShell} {
				wantOn := g != nil && *g
				for _, at := range []string{"", ScopeGlobal, ScopeProject, ScopeSession} {
					for _, mode := range []string{"", LeanScripted, LeanDirect} {
						f := leanFixture{global: g, via: via, defVia: defVia, mode: mode, modeAt: at}
						name := fmt.Sprintf("global=%v via=%q def=%q mode=%q@%s", g != nil && *g, via, defVia, mode, at)
						if g == nil {
							name = fmt.Sprintf("global=unset via=%q def=%q mode=%q@%s", via, defVia, mode, at)
						}
						s := f.resolve(t, true)
						if s.Autostart != wantOn {
							t.Errorf("%s: on %v, want %v", name, s.Autostart, wantOn)
						}
						if s.Via != "" {
							t.Errorf("%s: via %q in lean", name, s.Via)
						}
						wantMode, wantFrom := LeanScripted, ViaFromDefault
						if mode != "" && at != "" {
							wantMode, wantFrom = mode, at
						}
						if s.LeanMode != wantMode || s.Scopes.LeanModeFrom != wantFrom {
							t.Errorf("%s: mode %q from %q, want %q from %q", name, s.LeanMode, s.Scopes.LeanModeFrom, wantMode, wantFrom)
						}
					}
				}
			}
		}
	}
}

// A lean mode in any file changes nothing in a legacy resolve: the server is
// what it is with no lean mode anywhere.
func TestResolveLegacy_LeanModeIgnored(t *testing.T) {
	for _, g := range []*bool{nil, boolp(true), boolp(false)} {
		for _, via := range []string{"", ViaShell} {
			for _, defVia := range []string{"", ViaShell} {
				base := leanFixture{global: g, via: via, defVia: defVia}.resolve(t, false)
				for _, at := range []string{ScopeGlobal, ScopeProject, ScopeSession} {
					for _, mode := range []string{LeanScripted, LeanDirect} {
						got := leanFixture{global: g, via: via, defVia: defVia, mode: mode, modeAt: at}.resolve(t, false)
						got.Args, base.Args = nil, nil
						if !reflect.DeepEqual(got, base) {
							t.Errorf("via=%q def=%q mode=%q@%s:\n got %+v\nwant %+v", via, defVia, mode, at, got, base)
						}
					}
				}
			}
		}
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

// A built-in may be direct in lean (D4).
func TestResolveLean_BuiltinDirect(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	if _, err := UpsertUserServer(ServerDocs, func(s *Spec) { s.LeanMode = LeanDirect }); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveFor(true, dir, dir, "", DefaultServers(dir, ""), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := byID(got)[ServerDocs]; s.LeanMode != LeanDirect {
		t.Errorf("%s: %q", ServerDocs, s.LeanMode)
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
