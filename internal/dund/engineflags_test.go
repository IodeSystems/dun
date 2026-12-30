package dund

import "testing"

// --no-tools and --no-exec are engine flags a client may pass; --no-rag and --no-lsp reach
// dund as --rag=false and --lsp=false.
func TestCheckArgs_NoToolsRagLsp(t *testing.T) {
	if err := checkArgs([]string{"--no-tools", "--no-exec", "--rag=false", "--lsp=false"}); err != nil {
		t.Error(err)
	}
	if err := checkArgs([]string{"--media", "x.png"}); err == nil {
		t.Error("--media is a one-shot flag, not an engine flag")
	}
}

// --settle-delay=-1s turns settle off for a worker (dun mcp's default).
func TestCheckArgs_SettleDelay(t *testing.T) {
	for _, a := range [][]string{{"--settle-delay=-1s"}, {"--settle-delay", "-1s"}} {
		if err := checkArgs(a); err != nil {
			t.Error(a, err)
		}
	}
}

func TestCheckArgs_SettleDelayValidated(t *testing.T) {
	for _, a := range [][]string{{"--settle-delay=0"}, {"--settle-delay=30s"}, {"--settle-delay", "5m"}, {"--settle-delay=-1s"}} {
		if err := checkArgs(a); err != nil {
			t.Errorf("%v: %v", a, err)
		}
	}
	for _, a := range [][]string{{"--settle-delay=1s"}, {"--settle-delay=29s"}, {"--settle-delay=soon"}, {"--settle-delay=-1"},
		{"--settle-delay", "--no-tools"}, {"--settle-delay"}, {"--model", "--url=x"}} {
		if err := checkArgs(a); err == nil {
			t.Errorf("%v must be refused", a)
		}
	}
}

// --profile is checked as the engine resolves it: a work-style profile
// (default, its old name, too) or a sandbox (deprecated) passes; lean,
// legacy and an unknown name are refused here, not by the engine.
func TestCheckArgs_Profile(t *testing.T) {
	for _, a := range [][]string{{"--profile", "vanilla"}, {"--profile=task-driver"}, {"--profile", "default"}, {"--profile", "secure"}} {
		if err := checkArgs(a); err != nil {
			t.Errorf("%v: %v", a, err)
		}
	}
	for _, a := range [][]string{{"--profile", "legacy"}, {"--profile=lean"}, {"--profile", "x"}} {
		if err := checkArgs(a); err == nil {
			t.Errorf("%v must be refused", a)
		}
	}
}

// --data is the engine's data policy (internal/datapolicy).
func TestCheckArgs_Data(t *testing.T) {
	for _, a := range [][]string{{"--data", "off"}, {"--data=zdr"}} {
		if err := checkArgs(a); err != nil {
			t.Errorf("%v: %v", a, err)
		}
	}
	if err := checkArgs([]string{"--data", "maybe"}); err == nil {
		t.Error("--data maybe taken")
	}
}

// --timeout and --timeout-grace are durations, as --settle-delay is.
func TestCheckArgs_TimeoutIsADuration(t *testing.T) {
	for _, a := range []string{"--timeout=abc", "--timeout-grace=soon"} {
		if err := checkArgs([]string{a}); err == nil {
			t.Errorf("%s taken", a)
		}
	}
	if err := checkArgs([]string{"--timeout=0s", "--timeout-grace=-1s"}); err != nil {
		t.Fatal(err)
	}
}

// A client run's own engine (its exe, same uid) takes proto.ClientRunFlags
// as --name=value; no other client's create does, nor the bare form.
func TestCheckArgs_ClientRunFlags(t *testing.T) {
	for _, a := range [][]string{{"--effort=high"}, {"--tool-call-turn-limit=9"}, {"--tier-high=gw/m"}} {
		if err := checkArgsFor(a, true); err != nil {
			t.Errorf("a client run's %v: %v", a, err)
		}
		if err := checkArgs(a); err == nil {
			t.Errorf("another create took %v", a)
		}
	}
	if err := checkArgsFor([]string{"--effort", "high"}, true); err == nil {
		t.Error("the bare form taken")
	}
	if err := checkArgsFor([]string{"--key=sk"}, true); err == nil {
		t.Error("--key taken")
	}
}
