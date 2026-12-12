package acp

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// session/new answers without waiting on the engine's start: dund named
// the session, and the engine has said nothing else (no settings, no
// models, no ready). It used to wait up to 5s for them (configWait).
func TestNewSession_DoesNotWaitForTheEngine(t *testing.T) {
	old := configWait
	configWait = configWaitDefault // the product's, not the other tests' 50ms
	t.Cleanup(func() { configWait = old })
	r := newRig(t)
	answered := make(chan error, 1)
	go func() {
		_, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
		answered <- err
	}()
	// Well under the 5s the old wait took: an answer this soon did not
	// wait for settings that never come.
	if err := testwait.Recv(t, "session/new's answer with the engine still starting", 2*time.Second, answered); err != nil {
		t.Fatal(err)
	}
}

// The engine's phases reach the editor as session_info_update's _meta
// "dun/phases": what runs while it runs, then the summary with the
// bridge's own part of session/new.
func TestStartupPhases_ReachTheEditor(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	_ = sid
	phases := func() []phasesMeta {
		var out []phasesMeta
		for _, u := range r.ed.take() {
			if u.SessionInfoUpdate == nil {
				continue
			}
			m, ok := u.SessionInfoUpdate.Meta.Value()
			if !ok || m[phasesKey] == nil {
				continue
			}
			var pm phasesMeta
			if err := json.Unmarshal(m[phasesKey], &pm); err != nil {
				t.Fatal(err)
			}
			out = append(out, pm)
		}
		return out
	}
	r.d.emit(&proto.Phases{Scope: proto.PhasesStartup, Running: "tools", ElapsedMS: 120,
		Timing: &proto.Timing{TotalMS: 120, Running: "tools", Phases: []proto.Phase{{Name: "config", MS: 20}}}})
	var got []phasesMeta
	testwait.Until(t, "the running phase", 0, func() bool { got = append(got, phases()...); return len(got) > 0 })
	if got[0].Scope != "startup" || got[0].Running != "tools" || got[0].Done {
		t.Fatalf("running: %+v", got[0])
	}
	r.d.emit(&proto.Phases{Scope: proto.PhasesStartup, ElapsedMS: 300, Done: true,
		Timing: &proto.Timing{TotalMS: 300, Phases: []proto.Phase{{Name: "config", MS: 20}, {Name: "tools", MS: 280, StartMS: 20}}}})
	got = nil
	testwait.Until(t, "the done phases", 0, func() bool { got = append(got, phases()...); return len(got) > 0 })
	d := got[0]
	if !d.Done || d.Summary != "0.30s (config 0.02, tools 0.28)" {
		t.Fatalf("done: %+v", d)
	}
	if d.Bridge == nil {
		t.Fatal("the done phases lack the bridge's part of session/new")
	}
	var names []string
	for _, p := range d.Bridge.Phases {
		names = append(names, p.Name)
	}
	for _, want := range []string{"dund (connect, or start it)", "dund hello", "create (the engine names its session)", "subscribe", "first snapshot"} {
		if !slices.Contains(names, want) {
			t.Errorf("the bridge's phases %v lack %q", names, want)
		}
	}
}
