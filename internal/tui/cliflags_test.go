package tui

import (
	"slices"
	"testing"
)

// The flags reach the engine's argv, and dund's argv filter, for the TUI.
func TestFlags_PassToTheEngine(t *testing.T) {
	o := TuiOpts{Workspace: "/ws", Suggest: true, Rag: "false", NoTools: true}
	for _, mode := range []string{"--engine", "--tui"} {
		args := ProcArgs(o, mode)
		for _, want := range []string{"--no-tools", "--rag=false"} {
			if !slices.Contains(args, want) {
				t.Errorf("%s argv lacks %s: %v", mode, want, args)
			}
		}
	}
	eng := EngineArgs(o)
	if !slices.Contains(eng, "--no-tools") || !slices.Contains(eng, "--rag=false") {
		t.Errorf("dund engine args: %v", eng)
	}
	if slices.Contains(ProcArgs(TuiOpts{Workspace: "/ws", Suggest: true}, "--engine"), "--no-tools") {
		t.Error("--no-tools without being asked")
	}
}

// The key is never on the engine's argv: it is visible in process listings,
// and the engine resolves it from DUN_LLM_KEY env or config.
func TestKeyNotOnArgv(t *testing.T) {
	o := TuiOpts{Workspace: "/ws", Key: "sk-secret", Suggest: true}
	for _, mode := range []string{"--engine", "--tui"} {
		args := ProcArgs(o, mode)
		for i, a := range args {
			if a == "--key" {
				t.Fatalf("%s argv carries --key at %d: %v", mode, i, args)
			}
			if a == "sk-secret" {
				t.Fatalf("%s argv carries the key value at %d: %v", mode, i, args)
			}
		}
	}
}
