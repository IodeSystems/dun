package harness

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/iodesystems/agentkit/mcpmgr"
)

type stubPeers struct{}

func (stubPeers) List(context.Context) ([]PeerSession, error) { return nil, nil }
func (stubPeers) Send(context.Context, string, string, bool) (PeerSent, error) {
	return PeerSent{}, nil
}
func (stubPeers) LoopCtl(context.Context, time.Duration, bool, string) (LoopState, error) {
	return LoopState{}, nil
}

func sessionHas(h *Harness, name string) bool {
	for _, n := range toolNamesOf(h) {
		if n == name {
			return true
		}
	}
	return false
}

func TestExecToolDef_PersonNote(t *testing.T) {
	if d := execToolDef(true, nil).Function.Description; !strings.Contains(d, "If the user writes while you wait") {
		t.Errorf("with a person: %s", d)
	}
	d := execToolDef(false, nil).Function.Description
	if strings.Contains(d, "user") || !strings.Contains(d, "do not sleep or poll") || !strings.Contains(d, "sub-agent finishes while you wait") {
		t.Errorf("without a person: %s", d)
	}
}

func TestSkillsUsable(t *testing.T) {
	sk := []Skill{
		{Name: "plain", Description: "no tools named"},
		{Name: "dotted", Description: "uses mcp__claude_ai_Docs__create"},
		{Name: "hosted", Description: "uses mcp__corp-wiki__search"},
		{Name: "gone", Description: "uses mcp__claude-in-chrome__* and mcp__remote-devices__computer_*"},
	}
	tools := []mcpmgr.MCPTool{{Name: "create", ServerID: "claude.ai Docs"}}
	var got []string
	for _, s := range skillsUsable(sk, tools, "corp_wiki") {
		got = append(got, s.Name)
	}
	if strings.Join(got, " ") != "plain dotted hosted" {
		t.Errorf("kept %v", got)
	}
}

func TestSkillDesc_CutsByRuneAtAWord(t *testing.T) {
	if d := "short one"; skillDesc(d) != d {
		t.Error("a short description changed")
	}
	long := strings.Repeat("héllo wörld ", 30)
	got := skillDesc(long)
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "…") || utf8.RuneCountInString(got) > skillDescMax {
		t.Errorf("cut: %q (%d runes)", got, utf8.RuneCountInString(got))
	}
	if body := strings.TrimSuffix(got, "…"); !strings.HasSuffix(body, "wörld") && !strings.HasSuffix(body, "héllo") {
		t.Errorf("not cut at a word: %q", got)
	}
	if got := skillDesc(strings.Repeat("é", 300)); utf8.RuneCountInString(got) != skillDescMax {
		t.Errorf("no space to cut at: %d runes", utf8.RuneCountInString(got))
	}
}

func closeNode(t *testing.T, sa *subAgent, args string) {
	t.Helper()
	id := args[strings.Index(args, `"id":"`)+6:]
	id = id[:strings.Index(id, `"`)]
	sa.harness().childPlanTool().Dispatch(context.Background(), "plan_update", `{"id":"`+id+`","status":"doing"}`)
	if out := sa.harness().childPlanTool().Dispatch(context.Background(), "plan_close", args); strings.Contains(out, "ERROR") {
		t.Fatalf("plan_close: %q", out)
	}
}
