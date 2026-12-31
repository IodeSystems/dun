//go:build unix

package acpgw

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The gateway's start runs `dun dund wake` with its dun agent, in the
// agent's environment; a dun too old to know it is a logged line, not a
// failed start. No dun agent: nothing runs. (The wake itself, a cut turn
// continued with no desk: cmd/dun TestGatewayStartResumesACutTurnWithNoDesk.)
func TestWakeDundRunsTheDunAgent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	got := filepath.Join(dir, "args")
	script := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	yes := true
	cases := []struct {
		name, body, want string
	}{
		{"new", `echo "$@ $WAKE_ENV" > ` + got + `; echo started dund: 1 session\(s\) to resume`, "started dund: 1 session(s) to resume"},
		{"old", `echo 'Error: unknown command "wake" for "dund"' >&2; exit 1`, `dun dund wake: Error: unknown command "wake" for "dund"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := NewServer(Config{Agents: map[string]AgentConfig{"dun": {Command: script(tc.name, tc.body), Args: []string{"acp"},
				Dun: &yes, Env: map[string]string{"WAKE_ENV": "agent-env"}}}}, "tok", t.Logf)
			defer s.Close()
			if line := s.WakeDund(context.Background()); line != tc.want {
				t.Fatalf("got %q, want %q", line, tc.want)
			}
		})
	}
	if b, err := os.ReadFile(got); err != nil || strings.TrimSpace(string(b)) != "dund wake agent-env" {
		t.Fatalf("the agent ran with %q (%v)", b, err)
	}
	s := NewServer(Config{Agents: map[string]AgentConfig{"claude": {Command: script("claude", "exit 3")}}}, "tok", t.Logf)
	defer s.Close()
	if line := s.WakeDund(context.Background()); line != "" {
		t.Fatalf("no dun agent: %q", line)
	}
}
