package main

// The poly-lsp live check: the F4 sequence — bare /lsp, /lsp on, /lsp off,
// /lsp auto, /lsp manual, /lsp status — driven in a 48x24 tmux pane against
// the real dund of this checkout (this test binary as dun: testDun, in
// cmd/dun so the test binary is dun; the tmux driver is internal/handtest),
// the real pinned
// poly-lsp-mcp, and a stub LLM served from the test itself (the bin/ux walk
// precedent: a scratch HOME, no operator credentials, a hermetic git
// project). The captured pane is the evidence; every step waits on the pane
// the way the walks' wait_for does, never on a timer.
//
// It skips with a name when tmux, git or the pinned binary is absent
// (sp_1m9ccm3hj8q5h7xraw3h9h), so `go test ./...` stays green on a host that
// has not fetched the tools. The pinned binary is found where the repo puts
// it: $DUN_POLY_LSP_MCP (what tools/pinned-tools.sh exports), else that
// script's cache. The test never fetches: eval "$(tools/pinned-tools.sh)"
// does, and deps.json stays authoritative for the version and the sha256.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/handtest"
	"github.com/iodesystems/dun/internal/testwait"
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
// not look on PATH for it), else that script's cache. "" when the machine
// has it not: the caller skips, naming the binary and how to put it there.
// A test fetches nothing.
func resolvePolyLSP(root string) string {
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
	dunFixture := testDun(t) // this test binary as dun (TestMain)
	handtest.Require(t, "tmux", "git")
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Clean(filepath.Join(root, "..", ".."))
	poly := resolvePolyLSP(root)
	if poly == "" {
		v := pinnedPolyLSPVersion(root)
		t.Skipf("hand-test: poly-lsp-mcp %s (release/deps.json) is not on this machine: set DUN_POLY_LSP_MCP or run eval \"$(tools/pinned-tools.sh)\"", v)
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
		// dund detaches from the session (it is a daemon: dun starts it
		// and lets go), and its engines and the poly-lsp daemon with it, so
		// killing the tmux session leaves them running; stop them here.
		stopScratchProcs(t, scratch)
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
		var err error
		if !testwait.Within(15*time.Second, func() bool { err = os.RemoveAll(scratch); return err == nil }) {
			t.Errorf("scratch %s not removed: %v", scratch, err)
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

	// dun as the fixture, named dun on the session's PATH (dund is dun).
	dunBin := filepath.Join(bin, "dun")
	if err := os.Symlink(dunFixture, dunBin); err != nil {
		t.Fatal(err)
	}
	project := seedProject(t, scratch)
	llmURL := startStubLLM(t)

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
	s := handtest.Start(t, handtest.Options{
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
	// Page up until the head is on the pane (each pgup is a key the TUI
	// takes in its own time, so each is followed by a look, not a timer).
	headUp := func() bool {
		head := normPane(s.Pane())
		return strings.Contains(head, "running") && strings.Contains(head, "session on")
	}
	up := false
	for i := 0; i < 6 && !up; i++ {
		s.Key("pgup")
		up = testwait.Within(2*time.Second, headUp)
	}
	if !up {
		t.Errorf("/lsp status does not report the server running with the session switch on (top of the conversation):\n%s", s.Pane())
	}
	for i := 0; i < 6; i++ {
		s.Key("pgdn")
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
func statusUntil(t *testing.T, s *handtest.Session, cmd, want string, timeout time.Duration, extra ...string) string {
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
			if testwait.Within(time.Until(deadline), func() bool {
				return absent(normPane(s.Pane()), extra...) == ""
			}) {
				return s.Pane()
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
func clearConvo(t *testing.T, s *handtest.Session) {
	t.Helper()
	// Not idle after esc: typing /clear would go to whatever holds the keys
	// (a palette, an ask), and the next step could match a stale reply.
	if !ensureComposer(t, s) {
		t.Fatalf("clearConvo: the composer is not idle, so the conversation cannot be cleared; pane:\n%s", s.Pane())
	}
	typeLine(s, "/clear drop jobs=stop plan=drop")
	// /clear drop runs immediately (no turn running yet); wait for the hint.
	if paneWait(t, s, "enter send", 15*time.Second) == "" {
		t.Fatalf("clearConvo: no idle composer after /clear; pane:\n%s", s.Pane())
	}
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
func composerIdle(t *testing.T, s *handtest.Session, timeout time.Duration) string {
	t.Helper()
	return paneWait(t, s, "enter send", timeout)
}

// ensureComposer closes whatever is over the conversation — esc, then wait
// for the composer's idle hint — so the next keystrokes go to the composer.
// It is a no-op when the hint is already on the pane. Returns true when the
// composer is idle, false when the hint never appeared (caller retries).
func ensureComposer(t *testing.T, s *handtest.Session) bool {
	t.Helper()
	if strings.Contains(normPane(s.Pane()), "enter send") {
		return true
	}
	s.Key("esc")
	return composerIdle(t, s, 10*time.Second) != ""
}

// paneWait is waitNorm without the fatality: "" when the text never appears,
// so the caller can retry the step instead of dying on the first miss.
func paneWait(t *testing.T, s *handtest.Session, text string, timeout time.Duration) string {
	t.Helper()
	var last string
	if testwait.Within(timeout, func() bool {
		last = s.Pane()
		return strings.Contains(normPane(last), text)
	}) {
		return last
	}
	return ""
}

// ── the absence case ────────────────────────────────────────────────────

// TestPolyLspCheckSkipsNamingTmuxOrPinnedBinaryWhenAbsent is the check's
// skip half (sp_1m9ccm3hj8q5h7xraw3h9h): with tmux off PATH the live check
// override, an empty cache — it skips naming
// override, an empty cache, a fetch that cannot run — it skips naming
// poly-lsp-mcp. Either way the suite stays green.
func TestPolyLspCheckSkipsNamingTmuxOrPinnedBinaryWhenAbsent(t *testing.T) {
	// tmux absent: Require names it (handtest.Missing is what it skips
	// with).
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if m := handtest.Missing("tmux"); m != "tmux" {
		t.Errorf("missing = %q, want tmux named", m)
	}

	// The pinned binary absent: no override and an empty cache — the
	// resolution finds nothing (and fetches nothing), so the live check
	// skips naming poly-lsp-mcp and how to put it there.
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Clean(filepath.Join(root, "..", ".."))
	empty := t.TempDir()
	t.Setenv("DUN_POLY_LSP_MCP", "")
	t.Setenv("XDG_CACHE_HOME", empty)
	t.Setenv("HOME", empty)
	if got := resolvePolyLSP(root); got != "" {
		t.Errorf("resolvePolyLSP with the binary absent = %q, want \"\" (the skip names it)", got)
	}
	// The version in the skip message comes from deps.json.
	if v := pinnedPolyLSPVersion(root); v == "" {
		t.Errorf("deps.json names no poly-lsp-mcp version; the skip would name none")
	}
}

// ── the run's scaffolding ───────────────────────────────────────────────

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

// stubModels are the models the stub lists: bin/ux's stub's (tools/ux
// stub.go), so the login reads as the walks' does.
var stubModels = []string{"chat-fast", "chat-standard", "chat-large", "code-standard", "code-large", "embed-small", "vision-standard"}

// startStubLLM serves an OpenAI-compatible stand-in from the test itself
// (GET /v1/models, POST /v1/chat/completions answering "ok", streamed or
// not) and returns its base URL. No operator credentials are involved, and
// nothing is built: the F4 sequence is slash commands, so no answer's
// content matters.
func startStubLLM(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	models := func(w http.ResponseWriter, r *http.Request) {
		var data []map[string]any
		for _, m := range stubModels {
			data = append(data, map[string]any{"id": m, "object": "model", "owned_by": "stub"})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
	}
	mux.HandleFunc("GET /v1/models", models)
	mux.HandleFunc("GET /models", models)
	chat := func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":{"message":"bad json"}}`, http.StatusBadRequest)
			return
		}
		usage := map[string]any{"prompt_tokens": 10, "completion_tokens": 1, "total_tokens": 11}
		if !req.Stream {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "stub-1", "object": "chat.completion", "model": req.Model,
				"choices": []any{map[string]any{"index": 0, "finish_reason": "stop",
					"message": map[string]any{"role": "assistant", "content": "ok"}}},
				"usage": usage,
			})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, v := range []any{
			map[string]any{"id": "stub-1", "object": "chat.completion.chunk", "model": req.Model,
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "content": "ok"}}}},
			map[string]any{"id": "stub-1", "object": "chat.completion.chunk", "model": req.Model,
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}}},
			map[string]any{"id": "stub-1", "object": "chat.completion.chunk", "model": req.Model,
				"choices": []any{}, "usage": usage},
		} {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}
	mux.HandleFunc("POST /v1/chat/completions", chat)
	mux.HandleFunc("POST /chat/completions", chat)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

// typeLine types a slash command and presses enter, the way the walks type.
func typeLine(s *handtest.Session, text string) {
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

// stopScratchProcs ends every process whose environment names scratch
// (dund, its engines, the poly-lsp daemon: all inherit the session's HOME),
// SIGTERM first and SIGKILL for what is still there after the wait. It reads
// /proc, so it is Linux only; elsewhere they are left to exit on their own.
func stopScratchProcs(t *testing.T, scratch string) {
	t.Helper()
	find := func() []int {
		ents, _ := os.ReadDir("/proc")
		var pids []int
		for _, e := range ents {
			pid, err := strconv.Atoi(e.Name())
			if err != nil || pid == os.Getpid() {
				continue
			}
			env, err := os.ReadFile(filepath.Join("/proc", e.Name(), "environ"))
			if err == nil && bytes.Contains(env, []byte("HOME="+filepath.Join(scratch, "home")+"\x00")) {
				pids = append(pids, pid)
			}
		}
		return pids
	}
	signal := func(sig syscall.Signal) {
		for _, pid := range find() {
			_ = syscall.Kill(pid, sig)
		}
	}
	signal(syscall.SIGTERM)
	if !testwait.Within(10*time.Second, func() bool { return len(find()) == 0 }) {
		signal(syscall.SIGKILL)
		if !testwait.Within(5*time.Second, func() bool { return len(find()) == 0 }) {
			t.Errorf("processes of %s still running: %v", scratch, find())
		}
	}
}

// normPane collapses the pane's line breaks and runs of spaces, so a phrase
// that 48 columns wrapped mid-way still matches.
func normPane(pane string) string {
	return strings.Join(strings.Fields(pane), " ")
}

// waitNorm is Session.WaitFor over the normalized pane.
func waitNorm(t *testing.T, s *handtest.Session, text string, timeout time.Duration) string {
	t.Helper()
	var last string
	if testwait.Within(timeout, func() bool {
		last = s.Pane()
		return strings.Contains(normPane(last), text)
	}) {
		return last
	}
	t.Fatalf("hand-test: %q did not appear on the pane within %s; last pane:\n%s", text, timeout, last)
	return ""
}
