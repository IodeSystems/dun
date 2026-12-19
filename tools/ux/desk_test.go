package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A desk walk's sizes are pixels, a phone's to a monitor's; none is a
// laptop's 1440×900.
func TestWalkSizes_Desk(t *testing.T) {
	got, err := walkSizes(walk{Kind: "desk", Sizes: []string{"390x844", "1440x900"}}, nil)
	if err != nil || !reflect.DeepEqual(got, []size{{390, 844}, {1440, 900}}) {
		t.Fatalf("got %v %v", got, err)
	}
	if got, err := walkSizes(walk{Kind: "desk"}, nil); err != nil || !reflect.DeepEqual(got, []size{{1440, 900}}) {
		t.Fatalf("none: got %v %v", got, err)
	}
	if _, err := walkSizes(walk{Kind: "desk", Sizes: []string{"48x24"}}, nil); err == nil {
		t.Error("a terminal's size accepted for the desk")
	}
	if _, err := walkSizes(walk{Sizes: []string{"390x844"}}, nil); err == nil {
		t.Error("a phone's pixels accepted for the terminal")
	}
}

// The desk's session, in order: the person's request makes the main
// agent ask with dunctl ask (its briefing whole), the call's result gets
// a reply, the discussion answers, and the person's answer resumes main.
func TestDeskReply_TheAsksWalk(t *testing.T) {
	tools := []json.RawMessage{json.RawMessage(`{"type":"function","function":{"name":"bash"}}`)}
	req := chatRequest{Tools: tools, Messages: []json.RawMessage{msg("user", "Get greet ready for Friday's release")}}
	_, call, args := cannedCall(req)
	var a struct{ Command string }
	if call != "bash" || json.Unmarshal([]byte(args), &a) != nil || !strings.HasPrefix(a.Command, "dunctl ask ") ||
		!strings.Contains(a.Command, "--recommend") || !strings.Contains(a.Command, "--why") {
		t.Fatalf("the request: call %q args %s", call, args)
	}
	req.Messages = append(req.Messages, msg("assistant", ""), msg("tool", "Added as step 1 of your plan: …"))
	if reply, call, _ := cannedCall(req); call != "" || reply != deskAsked {
		t.Fatalf("after the call: %q %q", reply, call)
	}
	// The discussion's brief quotes the request: it must not ask again.
	disc := chatRequest{Tools: tools, Messages: []json.RawMessage{msg("user", "Discuss one item with the person: … Get greet ready for Friday's release …")}}
	if reply, call, _ := cannedCall(disc); call != "" || reply != deskReady {
		t.Fatalf("the discussion's brief: %q %q", reply, call)
	}
	disc.Messages = append(disc.Messages, msg("assistant", deskReady), msg("user", "What will the team see each way?"))
	if reply, _, _ := cannedCall(disc); reply != deskDiscussed {
		t.Fatalf("the discussion: %q", reply)
	}
	for _, wake := range []string{`[dun] step 1 ("Which greeting…") answered by you` + "\nyou chose \"Keep it as it is\"",
		`[plan ask] step 1 ("Which greeting…"): you chose "Keep it as it is".`} {
		if reply, _, _ := cannedCall(chatRequest{Tools: tools, Messages: append(req.Messages, msg("user", wake))}); reply != deskKept {
			t.Fatalf("the answer %q: %q", wake, reply)
		}
	}
}

// A desk run's brief describes the screen it was walked on and names only
// its own step files; its marks come from the walk's result.
func TestAssemble_DeskBrief(t *testing.T) {
	dir := t.TempDir()
	run := filepath.Join(dir, "run")
	if err := os.Mkdir(run, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(p, s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	walkPath := filepath.Join(dir, "w.json")
	write(walkPath, `{"name":"desk-w","kind":"desk","sizes":["390x844","1440x900"],"steps":[{"id":"first","promise":"p"}]}`)
	write(filepath.Join(dir, "s.md"), "scenario")
	write(filepath.Join(run, "harness-walk.json"), `{"ok":true,"steps":[{"id":"first","ok":true,"did":["tapped \"Start\""]}],`+
		`"marks":[{"n":1,"label":"first","png":"01-first.png","txt":"01-first.txt"}]}`)
	write(filepath.Join(run, "01-first.png"), "png")
	write(filepath.Join(run, "01-first.txt"), "screen")
	write(filepath.Join(run, "harness-gateway.log"), "log")
	if err := runAssemble([]string{"-walk", walkPath, "-scenario", filepath.Join(dir, "s.md"), "-run", run,
		"-result", filepath.Join(run, "harness-walk.json"), "-size", "390x844"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(run, "BRIEF.md"))
	brief := string(b)
	if !strings.Contains(brief, "Your phone's browser, 390 by 844") || strings.Contains(brief, "terminal") {
		t.Errorf("brief does not describe the phone:\n%s", brief)
	}
	if strings.Contains(brief, "harness-") {
		t.Errorf("brief names a harness file:\n%s", brief)
	}
	txt, _ := os.ReadFile(filepath.Join(run, "01-first.txt"))
	if !strings.HasPrefix(string(txt), "STEP 01 — first\nYou did this to get here: tapped \"Start\"\n") {
		t.Errorf("step header: %q", txt)
	}
	var rf runFile
	if err := readJSON(filepath.Join(run, "run.json"), &rf); err != nil || !strings.HasPrefix(rf.Screen, "a phone, 390×844") || rf.Terminal != "" {
		t.Errorf("run.json screen %q terminal %q %v", rf.Screen, rf.Terminal, err)
	}
}
