package acp

import (
	"context"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// modeRig is a session whose engine reports profile prof, in mode mode.
func modeRig(t *testing.T, prof, mode string) (*rig, sdk.NewSessionResponse) {
	t.Helper()
	r := newRig(t)
	r.d.state = []any{&proto.Settings{Model: "m1", URL: "http://a", Provider: "a", Profile: prof, Mode: mode}}
	res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		t.Fatal(err)
	}
	return r, res
}

func modeUpdates(r *rig) []string {
	var out []string
	for _, u := range r.ed.take() {
		if u.CurrentModeUpdate != nil {
			out = append(out, string(u.CurrentModeUpdate.CurrentModeId))
		}
	}
	return out
}

// A task-driver session lists its four modes, the engine's current; a
// vanilla one lists none.
func TestModesListed(t *testing.T) {
	_, res := modeRig(t, "task-driver", "thesis")
	m := res.Modes
	if m == nil || m.CurrentModeId != "thesis" || len(m.AvailableModes) != 4 || m.AvailableModes[0].Id != "research" || m.AvailableModes[3].Id != "execute" {
		t.Fatalf("modes %+v", m)
	}
	if _, res := modeRig(t, "vanilla", ""); res.Modes != nil {
		t.Fatalf("vanilla lists modes: %+v", res.Modes)
	}
}

// set_mode sends the control "mode" and answers when the engine's
// settings say it, with no update repeating the answer; a mode the
// profile lacks is refused, nothing sent.
func TestSetMode(t *testing.T) {
	r, res := modeRig(t, "task-driver", "research")
	r.ed.take()
	if _, err := r.cc.SetSessionMode(context.Background(), sdk.SetSessionModeRequest{SessionId: res.SessionId, ModeId: "code"}); err == nil {
		t.Fatal("an unknown mode is not refused")
	}
	ch := make(chan error, 1)
	go func() {
		_, err := r.cc.SetSessionMode(context.Background(), sdk.SetSessionModeRequest{SessionId: res.SessionId, ModeId: "execute"})
		ch <- err
	}()
	c := r.d.next()
	if cc, ok := c.Payload.(*proto.ControlCmd); !ok || cc.ID != "mode" || cc.Action != "execute" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.Settings{Model: "m1", URL: "http://a", Provider: "a", Profile: "task-driver", Mode: "execute"},
		&proto.ControlEvent{ID: "mode", Action: "execute", Message: "mode: execute"})
	select {
	case err := <-ch:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("set_mode not answered")
	}
	if u := modeUpdates(r); len(u) != 0 {
		t.Errorf("an update repeats the answer: %v", u)
	}
}

// The model's switch (dunctl mode: the engine's settings change) is a
// current_mode_update; settings that keep the mode send none.
func TestModeUpdateFromModel(t *testing.T) {
	r, _ := modeRig(t, "task-driver", "research")
	r.ed.take()
	r.d.emit(&proto.Settings{Model: "m1", URL: "http://a", Provider: "a", Profile: "task-driver", Mode: "research"})
	r.d.emit(&proto.Settings{Model: "m1", URL: "http://a", Provider: "a", Profile: "task-driver", Mode: "grilling"})
	var got []string
	testwait.Within(0, func() bool {
		got = append(got, modeUpdates(r)...)
		return len(got) >= 1
	})
	if len(got) != 1 || got[0] != "grilling" {
		t.Fatalf("mode updates %v", got)
	}
}
