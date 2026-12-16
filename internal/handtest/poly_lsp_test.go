package handtest

// The poly-lsp live check: the F4 sequence — bare /lsp, /lsp on, /lsp off,
// /lsp auto, /lsp manual, /lsp status — driven in a 48x24 tmux pane against
// the real dund built from this checkout, the real pinned poly-lsp-mcp, and
// the stub LLM (the bin/ux walk precedent: a scratch HOME, no operator
// credentials, a hermetic git project). The captured pane is the evidence;
// every step waits on the pane the way the walks' wait_for does.
//
// It skips with a name when tmux, git or the pinned binary is absent
// (sp_1m9ccm3hj8q5h7xraw3h9h), so `go test ./...` stays green on a host that
// has not fetched the tools. The pinned binary is resolved the way the repo
// fetches it: $DUN_POLY_LSP_MCP (what tools/pinned-tools.sh exports), else
// its cache, else a fetch by that script — deps.json stays authoritative
// for the version and the sha256.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ── the pinned binary ───────────────────────────────────────────────────

type depsFile struct {
	Artifacts map[string]struct {
		Version string `json:"version"`
		Files   map[string]struct {
			URL    string `json:"url"`
			SHA256 string `json:"sha256"`
		} `json:"files"`
	} `json:"artifacts"`
}

// pinnedPolyLSPVersion is the version release/deps.json pins poly-lsp-mcp at.
func pinnedPolyLSPVersion(root string) string {
	b, err := os.ReadFile(filepath.Join(root, "release", "deps.json"))
	if err != nil {
		return ""
	}
	var d depsFile
	if json.Unmarshal(b, &d) != nil {
		return ""
	}
	return d.Artifacts["poly-lsp-mcp"].Version
}

// resolvePolyLSP finds the pinned poly-lsp-mcp binary for this os/arch:
// $DUN_POLY_LSP_MCP (the override tools/pinned-tools.sh exports — dun does
// not look on PATH for it), else that script's cache, else a fresh fetch by
// the script itself. "" when the machine has it not and the fetch fails: the
// caller skips, naming the binary and how to put it there.
func resolvePolyLSP(root string) string {
	return resolvePolyLSPWithFetch(root, func() error { return fetchPinnedPolyLSP(root) })
}

// fetchPinnedPolyLSP runs tools/pinned-tools.sh (the repo's fetcher: jq,
// curl, tar, sha256-checked against deps.json) and returns the binary it
// exports, or an error when the fetch could not run or found nothing.
func fetchPinnedPolyLSP(root string) error {
	cmd := exec.Command("bash", filepath.Join(root, "tools", "pinned-tools.sh"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("tools/pinned-tools.sh: %v: %s", err, strings.TrimSpace(string(out)))
	}
	for _, line := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "export DUN_POLY_LSP_MCP="); ok {
			if p := strings.Trim(strings.TrimSpace(v), "'\""); isExec(p) {
				return nil
			}
		}
	}
	return fmt.Errorf("the fetch exported no DUN_POLY_LSP_MCP")
}

// resolvePolyLSPWithFetch is resolvePolyLSP with the fetch step stood in
// for, so the absence case can make it fail without a machine state.
func resolvePolyLSPWithFetch(root string, fetch func() error) string {
	if p := os.Getenv("DUN_POLY_LSP_MCP"); p != "" && isExec(p) {
		return p
	}
	cache := os.Getenv("XDG_CACHE_HOME")
	if cache == "" {
		home, _ := os.UserHomeDir()
		cache = filepath.Join(home, ".cache")
	}
	pinned := filepath.Join(cache, "dun", "pinned")
	if v := pinnedPolyLSPVersion(root); v != "" {
		if p := filepath.Join(pinned, "poly-lsp-mcp-"+v, "poly-lsp-mcp"); isExec(p) {
			return p
		}
	}
	if p := filepath.Join(pinned, "bin", "poly-lsp-mcp"); isExec(p) {
		return p
	}
	// Cold cache: fetch, then look once more where the fetcher put it.
	if fetch() != nil {
		return ""
	}
	if v := pinnedPolyLSPVersion(root); v != "" {
		if p := filepath.Join(pinned, "poly-lsp-mcp-"+v, "poly-lsp-mcp"); isExec(p) {
			return p
		}
	}
	if p := filepath.Join(pinned, "bin", "poly-lsp-mcp"); isExec(p) {
		return p
	}
	return ""
}

func isExec(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir() && fi.Mode().Perm()&0o111 != 0
}

// ── the live check ──────────────────────────────────────────────────────

// TestPolyLspSwitchSequenceUnderRealDund drives the F4 sequence at 48x24
// over tmux under the real dund: bare /lsp lists the table, /lsp on starts
// the code server, /lsp status shows it running and the session switch on,
// /lsp off stops it, /lsp auto turns the project switch on, /lsp manual
// turns it off again. Each assertion reads the pane back, normalized over
// line breaks (48 columns wrap the status lines mid-phrase).
func TestPolyLspSwitchSequenceUnderRealDund(t *testing.T) {
	Require(t, "tmux", "git", "go")
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Clean(filepath.Join(root, "..", ".."))
	poly := resolvePolyLSP(root)
	if poly == "" {
		v := pinnedPolyLSPVersion(root)
		t.Skipf("hand-test: poly-lsp-mcp %s (release/deps.json) is not on this machine: set DUN_POLY_LSP_MCP or run eval \"$(tools/pinned-tools.sh)\" (the fetch failed)", v)
	}

	// Not t.TempDir: the real dund and the poly-lsp daemon can outlive the
	// tmux session by a moment and keep writing into the scratch HOME, so
	// testing's own cleanup races them and fails on "directory not empty".
	// The session is killed first (Start's cleanup, registered later, runs
	// first); this then retries the removal until the writers are gone.
	scratch, err := os.MkdirTemp("", "polylsp-f4")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			// Keep the scratch on failure, and print dund's log (the
			// session service's own account of what died): a run that died
			// is the one whose evidence matters.
			t.Logf("scratch kept for diagnosis: %s", scratch)
			for _, name := range []string{
				filepath.Join(scratch, "home", ".dun", "dund.log"),
			} {
				if b, err := os.ReadFile(name); err == nil {
					t.Logf("%s (%d bytes):\n%s", name, len(b), b)
				} else {
					t.Logf("no %s: %v", name, err)
				}
			}
			digestTrace(t, scratch)
			return
		}
		digestTrace(t, scratch)
		deadline := time.Now().Add(15 * time.Second)
		for {
			if err := os.RemoveAll(scratch); err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Errorf("scratch %s not removed: %v", scratch, err)
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
	})
	home := filepath.Join(scratch, "home")
	runtimeDir := filepath.Join(scratch, "runtime")
	bin := filepath.Join(scratch, "bin")
	for _, d := range []string{home, runtimeDir, bin, filepath.Join(home, ".dun")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	dunBin := buildGo(t, root, filepath.Join(bin, "dun"), "./cmd/dun")
	uxBin := buildGo(t, root, filepath.Join(scratch, "ux"), "./tools/ux")
	project := seedProject(t, scratch)
	llmURL := startStubLLM(t, uxBin, scratch)

	env := []string{
		"HOME=" + home,
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
		"XDG_RUNTIME_DIR=" + runtimeDir,
		"DUN_HOME=" + filepath.Join(home, ".dun"),
		"PATH=" + bin + ":/usr/local/bin:/usr/bin:/bin",
		"USER=dun", "LOGNAME=dun", "SHELL=/bin/sh",
		"LANG=C.UTF-8", "TERM=xterm-256color", "COLORTERM=truecolor",
		"DUN_NO_BROWSER=1", "DUN_NO_AUTOBUILD=1", "DUN_NO_SELFUPDATE=1",
		"DUN_TRACE=" + filepath.Join(scratch, "trace.jsonl"),
		"DUN_POLY_LSP_MCP=" + poly,
		"LLM_URL=" + llmURL, "LLM_KEY=sk-stub-0001",
		"GIT_CONFIG_NOSYSTEM=1",
	}
	s := Start(t, Options{
		Name: "polylsp-f4", Cols: 48, Rows: 24,
		Dir: project, Argv: []string{dunBin}, Env: env,
	})

	// The arrival, as the onboarding walk has it: the first screen, then a
	// sign-in against the stub (custom provider, its address and key, a
	// model chosen). F4 is judged against a running session.
	waitNorm(t, s, "ask dun to do something", 30*time.Second)
	// The session is up and no provider is configured: the "not logged in"
	// line is said when the engine's settings arrive (onboarding.go's
	// sayNeedLogin), so it is on the pane only once the attach completed and
	// the TUI holds the service connection. The first frame draws before the
	// attach does (startqueue.go): /login typed over the placeholder alone
	// can beat it, and the pick's restartWith then has no service to write
	// to — model.go's "no session service right now".
	waitNorm(t, s, "not logged in — type /login to connect", 30*time.Second)
	typeLine(s, "/login")
	waitNorm(t, s, "log in to an AI service", 15*time.Second)
	s.Key("enter") // the first row: custom, an OpenAI-compatible service
	waitNorm(t, s, "an OpenAI-compatible service", 15*time.Second)
	typeLine(s, strings.TrimSuffix(llmURL, "/v1"))
	typeLine(s, "sk-stub-0001")
	waitNorm(t, s, "chat-standard", 30*time.Second)
	typeLine(s, "chat-standard")
	waitNorm(t, s, "using chat-standard", 30*time.Second)

	// The login's model pick restarts the session's engine through dund
	// (model.go: restartWith; a failed write says "no session service right
	// now — /reconnect") and leaves the TUI in its starting state until it
	// succeeds. Wait for the composer's idle hint; if it does not come, the
	// pane's own way back: /reconnect, then the hint again. F4 is judged
	// against a running session, so the session must be running first.
	if composerIdle(t, s, 15*time.Second) == "" {
		up := false
		for i := 0; i < 3 && !up; i++ {
			s.Key("esc")
			typeLine(s, "/reconnect")
			up = composerIdle(t, s, 15*time.Second) != ""
		}
		if !up {
			t.Fatalf("the composer never went idle after login (the session never came up); last pane:\n%s", s.Pane())
		}
	}

	// Bare /lsp: the languages table (catalog.go opens it; USER 2026-10-28).
	// It lists what the real poly-lsp-mcp knows — go and its gopls among
	// them — which is the spec's "lists the available" read against the code.
	typeLine(s, "/lsp")
	waitNorm(t, s, "/lsp ·", 30*time.Second)
	pane := waitNorm(t, s, "languages", 10*time.Second)
	if !strings.Contains(waitNorm(t, s, "gopls", 10*time.Second), "gopls") {
		t.Errorf("the table lacks gopls:\n%s", pane)
	}
	// The barrier that proves the table is closed: the bottom status hint
	// back to the composer's own ("… enter send · …"). A screen over the
	// conversation replaces the hint with its own (tui_view.go, the
	// activeScreen case), so this string is on the pane only while the
	// composer owns the keys — the header-absent + placeholder pair is not:
	// the placeholder shows without focus, and the table can still be up.
	ensureComposer(t, s)

	// /lsp on: the code server starts for this session, and the session
	// switch is set. clearConvo empties the conversation first so the reply
	// is the only content on screen — no scrolling, no stale matches from
	// previous steps.
	clearConvo(t, s)
	st := statusUntil(t, s, "/lsp on", "session on (saved to", 90*time.Second, "running")
	if !strings.Contains(normPane(st), "running") {
		t.Errorf("/lsp on left the server unstarted; last pane:\n%s", st)
	}

	// /lsp status: the code server's report (the spec's status row). The
	// report is taller than the 24-row pane at 48 columns — its head
	// ("poly-lsp: running · N tools · … switches: … session on") scrolls off
	// the top and its tail (the commands section) is the only part always
	// on screen. So: wait for the tail's last phrase ("bare shows it", which
	// no switch reply prints — unique once the conversation is cleared),
	// then scroll to the conversation's top (pgup from the composer scrolls
	// the viewport, tui_input.go) and read the state there; page back down
	// to re-pin before the next step.
	clearConvo(t, s)
	statusUntil(t, s, "/lsp status", "bare shows it", 30*time.Second)
	for i := 0; i < 6; i++ {
		s.Key("pgup")
		time.Sleep(150 * time.Millisecond)
	}
	head := normPane(s.Pane())
	if !strings.Contains(head, "running") || !strings.Contains(head, "session on") {
		t.Errorf("/lsp status does not report the server running with the session switch on (top of the conversation):\n%s", s.Pane())
	}
	for i := 0; i < 6; i++ {
		s.Key("pgdn")
		time.Sleep(150 * time.Millisecond)
	}

	// /lsp off: it stops. Clear first so the reply is the only content.
	clearConvo(t, s)
	statusUntil(t, s, "/lsp off", "session off (saved to", 30*time.Second, "stopped")

	// /lsp auto: the project switch on. /lsp manual: off again.
	clearConvo(t, s)
	statusUntil(t, s, "/lsp auto", "project on (saved to", 30*time.Second)
	clearConvo(t, s)
	statusUntil(t, s, "/lsp manual", "project off (saved to", 30*time.Second)

	t.Logf("final pane:\n%s", s.Pane())
}

// statusUntil sends cmd until the pane says want, and fails the test with the
// last pane when the timeout runs out. The caller must ensure the pane is
// clear of the marker before the first send (via clearConvo or a fresh
// session) so a match cannot come from a previous step's reply still on
// screen.
//
// The extras are phrases the reply must also carry once it is there (the
// server takes a moment to start and stop, so the state settles after the
// switch line): they are polled for without resending, since the reply has
// arrived.
//
// It re-asserts before every send: if the composer is not idle it sends esc
// and waits for the hint first, and it skips the send entirely when the keys
// are not the composer's. After the send it waits for the composer's idle
// hint again before reading — a capture taken while the TUI still processes
// the keys shows the palette over a compressed conversation, hiding the
// reply's tail. If the command never renders, it retries within the timeout
// rather than dying on the first miss.
func statusUntil(t *testing.T, s *Session, cmd, want string, timeout time.Duration, extra ...string) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		if !ensureComposer(t, s) {
			last = s.Pane() // a screen or the palette holds the keys; retry
			continue
		}
		typeLine(s, cmd) // send the command ONCE per outer iteration
		// Poll for want within a grace window WITHOUT resending. Typing a
		// slash command opens the command palette, so a resend before the
		// reply has rendered corrupts the very read the reply needs to be
		// seen in; the reply takes a moment, so poll first and resend only if
		// the marker never arrives.
		if paneWait(t, s, want, 8*time.Second) != "" {
			last = s.Pane()
			// Wait for the state to settle around the reply, no resend.
			for time.Now().Before(deadline) {
				if absent(normPane(s.Pane()), extra...) == "" {
					return s.Pane()
				}
				time.Sleep(300 * time.Millisecond)
			}
			last = s.Pane()
			continue
		}
		// The marker never arrived after a full grace window: the command was
		// likely lost (the composer was not idle when the keys landed). The
		// next outer iteration's ensureComposer + typeLine resends it.
		last = s.Pane()
	}
	t.Fatalf("the status never said %q within %s; last pane:\n%s", want, timeout, last)
	return ""
}

// clearConvo clears the conversation (and any open jobs or plan items) so the
// next statusUntil step starts from a pane that carries none of the previous
// step's reply. It waits for the composer's idle hint before returning.
func clearConvo(t *testing.T, s *Session) {
	t.Helper()
	if !ensureComposer(t, s) {
		return // already idle; proceed
	}
	typeLine(s, "/clear drop jobs=stop plan=drop")
	// /clear drop runs immediately (no turn running yet); wait for the hint.
	paneWait(t, s, "enter send", 15*time.Second)
}

// absent names the first of phrases the pane does not carry, or "" when it
// carries them all.
func absent(pane string, phrases ...string) string {
	for _, p := range phrases {
		if !strings.Contains(pane, p) {
			return p
		}
	}
	return ""
}

// composerIdle is the bottom hint's waiting: the composer's own key hint
// ("enter send", findings5_test.go's "ready · enter send · …"), which only
// an idle composer renders. A screen over the conversation replaces the hint
// with its own (tui_view.go, the activeScreen case), busy says "working…",
// an ask says its own line, so this string is on the pane only when the
// composer owns the keys. The placeholder is not such a state: it shows
// without focus (tui_test.go) and a screen hides the input entirely
// (serverwire_test.go). Matched without the trailing "·": fitHints drops
// hints from the end at 48 columns and may take the separator with them.
// Non-fatal: returns "" when the hint never appears, so callers can retry.
func composerIdle(t *testing.T, s *Session, timeout time.Duration) string {
	t.Helper()
	return paneWait(t, s, "enter send", timeout)
}

// ensureComposer closes whatever is over the conversation — esc, then wait
// for the composer's idle hint — so the next keystrokes go to the composer.
// It is a no-op when the hint is already on the pane. Returns true when the
// composer is idle, false when the hint never appeared (caller retries).
func ensureComposer(t *testing.T, s *Session) bool {
	t.Helper()
	if strings.Contains(normPane(s.Pane()), "enter send") {
		return true
	}
	s.Key("esc")
	return composerIdle(t, s, 10*time.Second) != ""
}

// paneWait is waitNorm without the fatality: "" when the text never appears,
// so the caller can retry the step instead of dying on the first miss.
func paneWait(t *testing.T, s *Session, text string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		last = s.Pane()
		if strings.Contains(normPane(last), text) {
			return last
		}
		time.Sleep(100 * time.Millisecond)
	}
	return ""
}

// ── the absence case ────────────────────────────────────────────────────

// TestPolyLspCheckSkipsNamingTmuxOrPinnedBinaryWhenAbsent is the check's
// skip half (sp_1m9ccm3hj8q5h7xraw3h9h): with tmux off PATH the live check
// skips naming tmux; with the pinned binary nowhere to be found — no
// override, an empty cache, a fetch that cannot run — it skips naming
// poly-lsp-mcp. Either way the suite stays green.
func TestPolyLspCheckSkipsNamingTmuxOrPinnedBinaryWhenAbsent(t *testing.T) {
	// tmux absent: Require names it.
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	r := &recorder{}
	Require(r, "tmux")
	if !strings.Contains(r.skipped, "tmux") {
		t.Errorf("skip = %q, want tmux named", r.skipped)
	}

	// The pinned binary absent: no override, an empty cache, and a fetch
	// that fails (as it does without jq or the network) — the resolution
	// finds nothing, so the live check skips naming poly-lsp-mcp and how
	// to put it there.
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Clean(filepath.Join(root, "..", ".."))
	empty := t.TempDir()
	t.Setenv("DUN_POLY_LSP_MCP", "")
	t.Setenv("XDG_CACHE_HOME", empty)
	t.Setenv("HOME", empty)
	if got := resolvePolyLSPWithFetch(root, func() error { return fmt.Errorf("no jq on PATH") }); got != "" {
		t.Errorf("resolvePolyLSP with the binary absent = %q, want \"\" (the skip names it)", got)
	}
	// The version in the skip message comes from deps.json.
	if v := pinnedPolyLSPVersion(root); v == "" {
		t.Errorf("deps.json names no poly-lsp-mcp version; the skip would name none")
	}
}

// ── the run's scaffolding ───────────────────────────────────────────────

// buildGo builds a package of this checkout into out.
func buildGo(t *testing.T, root, out, pkg string) string {
	t.Helper()
	cmd := exec.Command("go", "build", "-o", out, pkg)
	cmd.Dir = root
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", pkg, err, b)
	}
	return out
}

// seedProject is the workspace the check drives: a small git repository with
// a Go file, as bin/ux seeds its walks (history and an author, because an
// empty folder would put dun's "not a repository" path on screen).
func seedProject(t *testing.T, scratch string) string {
	t.Helper()
	project := filepath.Join(scratch, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"README.md": "# proj\n\nA small project the F4 check drives.\n",
		"go.mod":    "module example.invalid/proj\n\ngo 1.22\n",
		"main.go":   "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(project, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitEnv := append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Sam", "GIT_AUTHOR_EMAIL=sam@example.invalid",
		"GIT_COMMITTER_NAME=Sam", "GIT_COMMITTER_EMAIL=sam@example.invalid",
	)
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = project
		cmd.Env = gitEnv
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
	}
	run("init", "-q", "-b", "main")
	run("add", "-A")
	run("commit", "-qm", "start proj")
	return project
}

// startStubLLM runs the bin/ux stub (tools/ux llm: the seven models, canned
// answers) and returns its base URL. No operator credentials are involved.
func startStubLLM(t *testing.T, uxBin, scratch string) string {
	t.Helper()
	portFile := filepath.Join(scratch, "llm.addr")
	logFile := filepath.Join(scratch, "llm.log")
	cmd := exec.Command(uxBin, "llm", "--port-file", portFile, "--log", logFile)
	if err := cmd.Start(); err != nil {
		t.Fatalf("the stub LLM did not start: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(portFile); err == nil && len(b) > 0 {
			return "http://" + strings.TrimSpace(string(b)) + "/v1"
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("the stub LLM wrote no address within 10s (%s)", logFile)
	return ""
}

// typeLine types a slash command and presses enter, the way the walks type.
func typeLine(s *Session, text string) {
	s.Send(text)
	s.Key("enter")
}

// shortFields digests an event's listed fields, cut to 120 bytes each, for
// the one-line-per-event digest the failure report prints.
func shortFields(ev map[string]json.RawMessage, keys ...string) string {
	var parts []string
	for _, k := range keys {
		raw, ok := ev[k]
		if !ok {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if len(s) > 120 {
				s = s[:120] + "…"
			}
			parts = append(parts, k+"="+s)
		}
	}
	return strings.Join(parts, " ")
}

// digestTrace prints the session's event stream reduced to its shape — ms,
// seq, type, first fields — for every run, passing or failing: it is the
// timeline the run account compares, and 500KB of trace is not a log line.
func digestTrace(t *testing.T, scratch string) {
	b, err := os.ReadFile(filepath.Join(scratch, "trace.jsonl"))
	if err != nil {
		t.Logf("no trace.jsonl: %v", err)
		return
	}
	t.Logf("trace.jsonl events:")
	for _, line := range strings.Split(string(b), "\n") {
		var ev struct {
			MS  int64                      `json:"ms"`
			Env map[string]json.RawMessage `json:"ev"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		typ, _ := json.Marshal(ev.Env["type"])
		seq, _ := json.Marshal(ev.Env["seq"])
		t.Logf("ms=%d seq=%s type=%s %s", ev.MS, seq, typ, shortFields(ev.Env, "text", "error", "state", "detail"))
	}
}

// normPane collapses the pane's line breaks and runs of spaces, so a phrase
// that 48 columns wrapped mid-way still matches.
func normPane(pane string) string {
	return strings.Join(strings.Fields(pane), " ")
}

// waitNorm is Session.WaitFor over the normalized pane.
func waitNorm(t *testing.T, s *Session, text string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		last = s.Pane()
		if strings.Contains(normPane(last), text) {
			return last
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("hand-test: %q did not appear on the pane within %s; last pane:\n%s", text, timeout, last)
	return ""
}
