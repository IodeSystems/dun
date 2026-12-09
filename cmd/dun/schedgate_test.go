package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

// --gate takes one shell word: quoted as a shell quotes, or bare.
func TestCutGate(t *testing.T) {
	for _, c := range []struct{ in, gate, rest string }{
		{`--gate 'make check' report it`, "make check", "report it"},
		{`--gate "test -f \"a b\" && echo \$HOME" go`, `test -f "a b" && echo $HOME`, "go"},
		{`--gate=true go on`, "true", "go on"},
		{`--gate 'it'"'"'s' x`, "it's", "x"},
		{`--gate a\ b x`, "a b", "x"},
		{`--gate '' x`, "", "x"},
		{`--gate 'grep -q ok log'` + "\n  next line", "grep -q ok log", "next line"},
	} {
		g, r, ok, err := cutGate(c.in)
		if err != nil || !ok || g != c.gate || r != c.rest {
			t.Errorf("%q: gate %q rest %q ok %v err %v", c.in, g, r, ok, err)
		}
	}
	if _, r, ok, _ := cutGate("check the gate"); ok || r != "check the gate" {
		t.Errorf("no --gate: ok %v rest %q", ok, r)
	}
	for _, bad := range []string{`--gate 'open`, `--gate "open`, `--gate`, "--gate \nx"} {
		if _, _, ok, err := cutGate(bad); !ok || err == nil {
			t.Errorf("%q: ok %v err %v", bad, ok, err)
		}
	}
}

// /loop takes --gate before or after the interval; /schedule edit sets or
// clears one, with or without new text; the list shows it.
func TestLoopGateCommand(t *testing.T) {
	now := time.Date(2026, 10, 27, 14, 0, 0, 0, time.Local)
	f := &fakeSched{}
	last := func() proto.SchedReq { return f.reqs[len(f.reqs)-1] }
	msg := loopCmd(context.Background(), f.ask, `10m --gate 'curl -sf localhost:8080/health' say what changed`, now)
	if r := last(); r.Every != 10*time.Minute || r.Gate == nil || *r.Gate != "curl -sf localhost:8080/health" || r.Text != "say what changed" {
		t.Errorf("gate after interval: %+v", r)
	}
	if !strings.Contains(msg, "gate runs now") {
		t.Errorf("said %q", msg)
	}
	loopCmd(context.Background(), f.ask, `--gate "test \"\$(cat a)\" != \"\$(cat b)\"" 5m compare`, now)
	if r := last(); r.Every != 5*time.Minute || *r.Gate != `test "$(cat a)" != "$(cat b)"` || r.Text != "compare" {
		t.Errorf("gate before interval: %+v", r)
	}
	loopCmd(context.Background(), f.ask, `--gate 'make check' watch`, now)
	if r := last(); r.Every != proto.SelfPaced || *r.Gate != "make check" || r.Text != "watch" {
		t.Errorf("self-paced gate: %+v", r)
	}
	n := len(f.reqs)
	if msg := loopCmd(context.Background(), f.ask, `5m --gate 'oops prompt`, now); !strings.Contains(msg, "not closed") || len(f.reqs) != n {
		t.Errorf("unclosed quote: %q", msg)
	}

	run := func(action string) (string, string) { return schedCmd(context.Background(), f.ask, action, now) }
	msg, _ = run(`edit 7 --gate 'make lint'`)
	if r := last(); r.Action != "edit" || *r.Gate != "make lint" || r.Text != "" || !strings.Contains(msg, "gate `make lint`") {
		t.Errorf("edit gate: %+v, %q", r, msg)
	}
	msg, _ = run(`edit 7 --gate ''`)
	if r := last(); r.Gate == nil || *r.Gate != "" || !strings.Contains(msg, "gate cleared") {
		t.Errorf("clear gate: %+v, %q", r, msg)
	}
	run(`edit 7 --gate true new text`)
	if r := last(); *r.Gate != "true" || r.Text != "new text" {
		t.Errorf("gate and text: %+v", r)
	}
	run(`edit 7 plain text`)
	if r := last(); r.Gate != nil {
		t.Errorf("text alone touched the gate: %+v", r)
	}

	f.list = []proto.SchedEntry{{ID: 3, Session: "me", Name: "dun:140000", At: now.Add(10 * time.Minute), Every: 10 * time.Minute, Text: "go",
		Gate: "make check", Gated: 2, GateLast: &proto.GateRun{At: now.Add(-time.Minute), Exit: 2, First: "FAIL: TestX"}}}
	msg, _ = run("list")
	for _, want := range []string{"gate: make check", "exit 2: FAIL: TestX", "2 run(s) gated out"} {
		if !strings.Contains(msg, want) {
			t.Errorf("list lacks %q:\n%s", want, msg)
		}
	}
}
