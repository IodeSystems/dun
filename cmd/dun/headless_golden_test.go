package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/iodesystems/std/testwait"
)

// updateGolden rewrites testdata/headless/*.golden from this run.
var updateGolden = flag.Bool("update-headless", false, "rewrite testdata/headless/*.golden")

// `dun -p`'s scripting contract, recorded (docs/notes/coordinators-and-asks.md
// "dun -p and dund: A'", increment 1), standalone (DUN_P_DUND=0): the answer on stdout, the work and
// the diff on stderr, the exit code. Each case runs this tree's dun on a
// fake model and compares stdout, stderr and the exit code with its golden
// file, after the run's own paths, ids and branch names are replaced by
// names. Recorded on the callback printer, before increment 1; the
// event printer passes them unchanged.
func TestHeadlessGolden(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dun on a fake model, one process a case")
	}
	t.Parallel()
	cases := []struct {
		name  string
		args  []string
		stdin string
		git   bool
		// signal: send SIGINT once the model is asked, and hold its reply.
		signal bool
		// gate: the run's --timeout fires once the first token is printed
		// (clockGateEnv), not on the wall clock: load-independent.
		gate bool
		env  []string // more of the run's environment
	}{
		{name: "plain", args: []string{"-p", "plain: say the answer"}},
		{name: "stdin-task", args: []string{"-p"}, stdin: "plain: from stdin\n"},
		{name: "tool-diff", args: []string{"--worktree", "-p", "edit: write hello.txt"}, git: true},
		{name: "ask", args: []string{"-p", "ask: pick a color"}, stdin: "2\n"},
		{name: "usage", args: []string{"-p", "--engine", "two modes"}},
		{name: "usage-empty-stdin", args: []string{"-p"}},
		{name: "fatal", args: []string{"-p", "fail: the endpoint refuses"}},
		{name: "interrupted", args: []string{"-p", "hang: until interrupted"}, signal: true},
		{name: "timeout", args: []string{"--timeout", "2s", "--timeout-grace", "-1s", "-p", "hang: until the clock cuts it"}, gate: true},
		{name: "job-quiet", args: []string{"-p", "job: start the server"}, env: []string{quietJobEndEnv + "=1s"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel() // its own process, home and workspace
			llm := newGoldenLLM(t)
			home, ws := t.TempDir(), t.TempDir()
			if c.git {
				gitInit(t, ws)
			}
			cmd := exec.Command(testDun(t), append([]string{"--workspace", ws, "--no-suggest"}, c.args...)...)
			cmd.Dir = ws
			cmd.Env = append(noGitEnv(), "DUN_HOME="+home, "HOME="+home, "DUN_REGISTRY=off", "DUN_NO_AUTOBUILD=1",
				"DUN_NO_SELFUPDATE=1", "DUN_MEMORY=0", "DUN_CODE_SEARCH=0", "DUN_USER_RULES=0", "DUN_NO_BROWSER=1",
				"XDG_RUNTIME_DIR="+home, "RAGLIT_ROOT="+home+"/rag",
				"DUN_URL="+llm.srv.URL+"/v1", "DUN_MODEL=m", "DUN_LLM_KEY=k", "DUN_CHILD=", "DUN_DUND=",
				"DUN_P_DUND=0") // the standalone record; TestHeadlessThroughDund runs the default against it
			cmd.Env = append(cmd.Env, c.env...)
			gate := ""
			if c.gate {
				gate = newClockGate(t)
				cmd.Env = append(cmd.Env, clockGateEnv+"="+gate)
			}
			cmd.Stdin = strings.NewReader(c.stdin)
			var out, errb syncBuf
			cmd.Stdout, cmd.Stderr = &out, &errb
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if c.signal {
				testwait.Recv(t, "the model asked", 0, llm.hung)
				// Its first token printed: the ctrl-C lands in the stream.
				testwait.Until(t, "the first token printed", 0, func() bool { return strings.Contains(errb.String(), "Starting") })
				_ = cmd.Process.Signal(syscall.SIGINT) // this test's own process, by its handle
			}
			if c.gate {
				testwait.Until(t, "the first token printed", 0, func() bool { return strings.Contains(errb.String(), "Starting") })
				openClockGate(t, gate)
			}
			_ = cmd.Wait()
			killJobs(errb.String())
			got := fmt.Sprintf("exit: %d\n--- stdout ---\n%s--- stderr ---\n%s", cmd.ProcessState.ExitCode(),
				out.String(), goldenNorm(errb.String(), ws, home))
			path := filepath.Join("testdata", "headless", c.name+".golden")
			if *updateGolden {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (go test -run TestHeadlessGolden -update-headless writes it)", err)
			}
			if got != string(want) {
				t.Errorf("%s differs from its golden file\n--- got ---\n%s\n--- want ---\n%s", c.name, got, want)
			}
		})
	}
}

// killJobs kills the process groups of the jobs a run left running (its
// stderr names each: "kill -- -<pgid>"): a one-shot run ends past a quiet
// job, which runs on. They are this test's.
func killJobs(stderr string) {
	for _, m := range goldenJobGroup.FindAllStringSubmatch(stderr, -1) {
		if pg, err := strconv.Atoi(m[1]); err == nil && pg > 1 {
			_ = syscall.Kill(-pg, syscall.SIGKILL)
		}
	}
}

var goldenJobGroup = regexp.MustCompile(`kill -- -([0-9]+)`)

// syncBuf is a strings.Builder two copiers may write.
type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

var (
	// The log package's debug lines: their order against the stream is the
	// scheduler's, and their text is no contract.
	goldenLog     = regexp.MustCompile(`[0-9]{4}/[0-9]{2}/[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2} [^\n]*\n`)
	goldenSession = regexp.MustCompile(`\b[0-9]{8}-[0-9]{6}(-[0-9a-f]+)?\b|\b[0-9a-z]{20,}\b`)
	goldenTree    = regexp.MustCompile(`projects/[^/\s]+/worktrees/dun-worktree-[0-9]+`)
	goldenBranch  = regexp.MustCompile(`\bdun/[0-9A-Za-z._-]+`)
	goldenIndex   = regexp.MustCompile(`index [0-9a-f]+\.\.[0-9a-f]+`)
	// A job's pid, and the rest of its line: the line is cut to a width,
	// so the pid's digits move where it is cut.
	goldenPID = regexp.MustCompile(`\bpid [0-9]+ \(its process group: kill -- -[0-9]+\)[^\n]*`)
)

// goldenNorm is stderr with the run's own names in place of its paths,
// session ids and branch names.
func goldenNorm(s, ws, home string) string {
	for _, p := range []string{ws, home} {
		if r, err := filepath.EvalSymlinks(p); err == nil && r != p {
			s = strings.ReplaceAll(s, r, "$"+map[string]string{ws: "WS", home: "HOME"}[p])
		}
	}
	s = goldenLog.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, ws, "$WS")
	s = strings.ReplaceAll(s, home, "$HOME")
	s = goldenTree.ReplaceAllString(s, "$$TREE")
	s = goldenBranch.ReplaceAllString(s, "dun/$$BRANCH")
	s = goldenIndex.ReplaceAllString(s, "index $$A..$$B")
	s = goldenPID.ReplaceAllString(s, "pid $$PID …")
	// agentkit names a ctrl-C in the stream with or without "stream cut":
	// the same interrupt, by which goroutine saw it first.
	s = strings.ReplaceAll(s, "stream cut: interrupt signal received", "interrupt signal received")
	return goldenSession.ReplaceAllString(s, "$$ID")
}

// gitInit makes ws a repository with one commit.
func gitInit(t *testing.T, ws string) {
	t.Helper()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init"},
	} {
		c := exec.Command("git", args...)
		c.Dir, c.Env = ws, noGitEnv()
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// goldenLLM answers by the task's first word: plain replies; edit writes
// hello.txt by bash, then replies; ask asks by dunctl ask, then replies
// with the answer; fail refuses with a 400; hang holds the reply until the
// request ends.
type goldenLLM struct {
	srv      *httptest.Server
	hung     chan struct{}
	sawImage atomic.Bool // a request carried an image (--media)
	keys     sync.Map    // the bearer keys the requests carried
}

func newGoldenLLM(t *testing.T) *goldenLLM {
	l := &goldenLLM{hung: make(chan struct{}, 1)}
	l.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		l.keys.Store(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), true)
		body, _ := io.ReadAll(r.Body)
		if bytes.Contains(body, []byte(`"image_url"`)) {
			l.sawImage.Store(true)
		}
		var req struct {
			Messages []struct {
				Role       string          `json:"role"`
				Content    json.RawMessage `json:"content"`
				ToolCallID string          `json:"tool_call_id"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		task, result, nested := "", "", ""
		for _, m := range req.Messages {
			var c string
			if json.Unmarshal(m.Content, &c) != nil {
				c = string(m.Content)
			}
			if m.Role == "user" && task == "" {
				for _, k := range []string{"plain:", "edit:", "ask:", "fail:", "hang:", "crash:", "jobcut:", "job:", "nested:"} {
					if strings.Contains(c, k) {
						task = k
					}
				}
				if _, cmd, ok := strings.Cut(c, "nested: "); ok { // the rest of the line: a command its bash runs
					nested, _, _ = strings.Cut(cmd, "\n")
				}
			}
			if m.Role == "tool" {
				result = c
			}
		}
		if task == "" { // a side call (a title, a summary): a plain reply
			task = "plain:"
		}
		if task == "fail:" {
			http.Error(w, `{"error":{"message":"bad request: the golden model refuses"}}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "data: %s\n\n", b)
			w.(http.Flusher).Flush()
		}
		usage := map[string]any{"prompt_tokens": 100, "completion_tokens": 7, "total_tokens": 107}
		reply := func(text string) {
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": text}}}})
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "stop"}}, "usage": usage})
			fmt.Fprint(w, "data: [DONE]\n\n")
		}
		call := func(command string, more ...any) {
			a := map[string]any{"command": command}
			for i := 0; i+1 < len(more); i += 2 {
				a[more[i].(string)] = more[i+1]
			}
			args, _ := json.Marshal(a)
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": "call_1", "type": "function",
				"function": map[string]any{"name": "bash", "arguments": string(args)}}}}}}})
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "tool_calls"}}, "usage": usage})
			fmt.Fprint(w, "data: [DONE]\n\n")
		}
		switch {
		case task == "hang:":
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "Starting"}}}})
			select {
			case l.hung <- struct{}{}:
			default:
			}
			<-r.Context().Done()
		case task == "jobcut:" && result == "": // a job, then a turn that waits for the clock's cut
			call(`echo up; sleep 60`, "timeout", 1)
		case task == "jobcut:":
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "Waiting"}}}})
			<-r.Context().Done()
		case task == "job:" && result == "": // a server: a job after its 1s grace, printing once
			call(`echo up; sleep 60`, "timeout", 1)
		case task == "job:":
			reply("Started it.\n" + answerDelim + "\nThe server is up.")
		case task == "nested:" && result == "": // a -p inside this session's bash
			call(nested, "timeout", 120)
		case task == "nested:":
			reply("Ran it.\n" + answerDelim + "\n" + result)
		case task == "crash:": // the engine's exit mid-turn: its bash kills the engine, bash's parent
			call(`kill -9 $PPID`)
		case task == "edit:" && result == "":
			call(`printf 'hello\n' > hello.txt`)
		case task == "edit:":
			reply("Wrote hello.txt.\n" + answerDelim + "\nhello.txt written")
		case task == "ask:" && result == "":
			call(askCmd) // askreload_test.go's: a full briefing
		case task == "ask:":
			reply("Read the answer.\n" + answerDelim + "\nYou picked: " + strings.TrimSpace(result))
		default:
			reply("Thinking it over.\n" + answerDelim + "\nThe answer is 42.")
		}
	}))
	t.Cleanup(l.srv.Close)
	return l
}
