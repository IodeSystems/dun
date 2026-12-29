package harness

// Fake raglit and tool-server binaries, so a test can drive the harness the
// way a real session does: start a server by its id, let it be searched and
// armed, and read back what dun asked of it.
//
// The binary is THIS test binary re-executed (TestMain checks fakeBinEnv),
// behind a small sh wrapper named after the real command — dun picks the
// raglit CLI by the command's base name. What the fake was asked is appended
// to a log file, one line per CLI run, tool call or start.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/std/testwait"
)

const (
	fakeBinEnv  = "DUN_FAKE_BIN"  // the persona: raglit, srv, mcpx, exiter
	fakeLogEnv  = "DUN_FAKE_LOG"  // where the fake appends what it was asked
	fakeHitsEnv = "DUN_FAKE_HITS" // raglit: a JSON file of search hits, read per call
	// fakeSlowEnv is milliseconds the fake sleeps before it answers
	// initialize: a server slow to say anything.
	fakeSlowEnv = "DUN_FAKE_SLOW_MS"
	// fakeGateEnv is a file the fake waits for before it answers
	// initialize: a server that is slow for as long as the test says
	// (fakeGate), not for a time the test has to outrun.
	fakeGateEnv = "DUN_FAKE_GATE"
	// fakeToolsGateEnv is a file the fake waits for before it answers
	// tools/list: a discovery phase that lasts for as long as the test
	// says (fakeToolsGate), not for a time the test has to outrun.
	fakeToolsGateEnv = "DUN_FAKE_TOOLS_GATE"
	// fakeSetupEnv makes the fake raglit send its setup notification
	// ("raglit/setup", fakeRagSetup) as the mode says. Unset: none.
	fakeSetupEnv = "DUN_FAKE_SETUP"
)

// fakeBin writes dir/name, a wrapper that runs this test binary as persona,
// and returns its path and the log it writes.
func fakeBin(t *testing.T, name, persona string, env ...string) (cmd, logPath string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	logPath = filepath.Join(dir, "calls.log")
	vars := append([]string{fakeBinEnv + "=" + persona, fakeLogEnv + "=" + logPath}, env...)
	for i, v := range vars {
		k, val, _ := strings.Cut(v, "=")
		vars[i] = k + "='" + val + "'"
	}
	cmd = filepath.Join(dir, name)
	script := "#!/bin/sh\n" + strings.Join(vars, " ") + " exec '" + exe + "' \"$@\"\n"
	if err := writeExec(cmd, []byte(script)); err != nil {
		t.Fatal(err)
	}
	return cmd, logPath
}

// fakeGate is a gate for fakeGateEnv, shut: the env entry to give fakeBin,
// and the func that opens it.
func fakeGate(t *testing.T) (env string, openGate func()) {
	t.Helper()
	gate := filepath.Join(t.TempDir(), "gate")
	return fakeGateEnv + "=" + gate, func() {
		if err := os.WriteFile(gate, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// awaitGate is the fake's side of a gate: it waits, for as long as it
// takes (the test that shut the gate opens it, or kills the fake), for the
// gate file. A fake whose test is gone (its parent died: a timeout's
// panic, a kill) exits: before 2026-12-17 it waited for ever, and
// `harness.test mcp --root …` fakes of TestStart_MarksItsPhases (whose
// gate never opens) and TestRestart_DuringInFlightStart outlived their
// runs by days.
func awaitGate(gate string) {
	parent := os.Getppid()
	orphaned := func() bool { return os.Getppid() != parent }
	for !testwait.Within(time.Minute, func() bool {
		_, err := os.Stat(gate)
		return err == nil || orphaned()
	}) {
	}
	if orphaned() {
		fakeLogf("orphaned at a gate: exiting")
		os.Exit(3)
	}
}

// fakesGone fails t when a fake server that logged its start to logPath
// ("start <pid>") is still running: each is waited for, bounded, and one
// left over is killed so it does not outlive the run.
func fakesGone(t *testing.T, logPath string) {
	t.Helper()
	for _, l := range fakeLog(logPath) {
		f := strings.Fields(strings.TrimPrefix(strings.TrimPrefix(l, "start "), "pid="))
		if !strings.HasPrefix(l, "start ") || len(f) == 0 {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimPrefix(f[0], "pid="))
		if err != nil || pid <= 0 {
			continue
		}
		if !testwait.Eventually(t, func() bool { return !procAlive(pid) }) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Errorf("fake server %d outlived its session's Close", pid)
		}
	}
}

// procAlive reports whether pid runs: not gone, and not a zombie waiting
// to be reaped.
func procAlive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return true // no /proc (macOS): Kill said it is there
	}
	_, after, _ := strings.Cut(string(b), ") ")
	return !strings.HasPrefix(after, "Z")
}

// fakeToolsGate is fakeGate for the tools/list phase: the env entry for
// fakeBin, and the func that opens it.
func fakeToolsGate(t *testing.T) (env string, openGate func()) {
	t.Helper()
	env, open := fakeGate(t)
	return fakeToolsGateEnv + strings.TrimPrefix(env, fakeGateEnv), open
}

// fakeLog is the fake's log so far, one entry per line.
// argLines are the argv of each start the fake logged ("args …").
func argLines(log string) []string {
	var out []string
	for _, l := range fakeLog(log) {
		if a, ok := strings.CutPrefix(l, "args "); ok {
			out = append(out, a)
		}
	}
	return out
}

func fakeLog(path string) []string {
	b, _ := os.ReadFile(path)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func fakeLogf(format string, a ...any) {
	f, err := os.OpenFile(os.Getenv(fakeLogEnv), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, format+"\n", a...)
}

// fakeBinMain is the fake's whole life: a CLI run logs its argv and exits;
// a server run logs how it was started and serves MCP on stdio.
func fakeBinMain(persona string) {
	args := os.Args[1:]
	switch persona {
	case "raglit":
		if len(args) == 0 || args[0] != "serve" {
			fakeLogf("raglit %s", strings.Join(args, " "))
			return
		}
		fakeLogf("serve %s", strings.Join(args[1:], " "))
		if mode := os.Getenv(fakeSetupEnv); mode != "" {
			fakeAfterInit = func(out *bufio.Writer) { fakeRagSetup(out, mode) }
		}
		serveFake(raglitFakeTools)
	case "srv": // a plain tool server: logs its start and argv, answers query
		fakeLogf("start %d", os.Getpid())
		fakeLogf("args %s", strings.Join(args, " "))
		serveFake(map[string]func(map[string]any) string{
			"query": func(map[string]any) string { return "[]" },
		})
	case "mcpx": // tools with schemas, structured, error and image results (mcpctl_test.go)
		serveMcpxFake()
	case "exiter": // a server that dies on a call (serverrestart_test.go)
		fakeLogf("start pid=%d", os.Getpid())
		serveFake(map[string]func(map[string]any) string{
			"pid": func(map[string]any) string { return strconv.Itoa(os.Getpid()) },
			"crash": func(map[string]any) string {
				fmt.Fprintln(os.Stderr, "panic: boom")
				fmt.Fprintln(os.Stderr, "goroutine 1 [running]:")
				os.Exit(2)
				return ""
			},
		})
	}
}

// raglitFakeTools are the raglit tools dun calls: search answers from the
// hits file, get_document reads the document from disk.
var raglitFakeTools = map[string]func(map[string]any) string{
	"search": func(map[string]any) string {
		b, err := os.ReadFile(os.Getenv(fakeHitsEnv))
		if err != nil {
			return `{"hits":[]}`
		}
		return `{"hits":` + string(b) + `}`
	},
	"get_document": func(a map[string]any) string {
		p, _ := a["path"].(string)
		b, err := os.ReadFile(p)
		if err != nil {
			return "no document"
		}
		out, _ := json.Marshal(map[string]any{"text": string(b), "truncated": false})
		return string(out)
	},
	"ingest": func(a map[string]any) string { return `{"state":"pending"}` },
	// manage_index answers its arguments; action "boom" is a tool error.
	"manage_index": func(a map[string]any) string {
		if a["action"] == "boom" {
			return fakeToolError + "boom"
		}
		b, _ := json.Marshal(a)
		return string(b)
	},
}

// fakeAfterInit runs once, after the initialize reply is written.
var fakeAfterInit func(out *bufio.Writer)

// fakeToolError starts a fake tool's answer that is an isError result.
const fakeToolError = "!error "

// serveFake answers MCP over stdio with the given tools.
func serveFake(tools map[string]func(map[string]any) string) {
	in := bufio.NewReader(os.Stdin)
	out := bufio.NewWriter(os.Stdout)
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			return
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(line, &msg) != nil || len(msg.ID) == 0 {
			continue // a notification
		}
		var result any
		var rpcErr any
		switch msg.Method {
		case "initialize":
			if ms, err := strconv.Atoi(os.Getenv(fakeSlowEnv)); err == nil {
				time.Sleep(time.Duration(ms) * time.Millisecond)
			}
			if gate := os.Getenv(fakeGateEnv); gate != "" {
				awaitGate(gate)
			}
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": "fake", "version": "1"}}
		case "tools/list":
			if gate := os.Getenv(fakeToolsGateEnv); gate != "" {
				awaitGate(gate)
			}
			var list []map[string]any
			for name := range tools {
				list = append(list, map[string]any{"name": name, "description": "fake " + name,
					"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}})
			}
			result = map[string]any{"tools": list}
		case "tools/call":
			fn, ok := tools[msg.Params.Name]
			if !ok {
				rpcErr = map[string]any{"code": -32602, "message": "no tool " + msg.Params.Name}
				break
			}
			a, _ := json.Marshal(msg.Params.Arguments)
			fakeLogf("call %s %s", msg.Params.Name, a)
			text, isErr := strings.CutPrefix(fn(msg.Params.Arguments), fakeToolError)
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isErr}
		case "ping":
			result = map[string]any{}
		default:
			rpcErr = map[string]any{"code": -32601, "message": "no method " + msg.Method}
		}
		resp := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
		if rpcErr != nil {
			resp["error"] = rpcErr
		} else {
			resp["result"] = result
		}
		b, _ := json.Marshal(resp)
		out.Write(append(b, '\n'))
		out.Flush()
		if msg.Method == "initialize" && fakeAfterInit != nil {
			fakeAfterInit(out)
			fakeAfterInit = nil
		}
	}
}

// writeExec writes an executable file a test is about to run. It holds
// syscall.ForkLock while the file is open: a fork in that window (any
// parallel test's command) gives the child the write descriptor until it
// execs, and an exec of the file meanwhile fails with "text file busy"
// (ETXTBSY, golang/go#22315).
func writeExec(path string, data []byte) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(path, data, 0o755)
}

// fakeSrvID is the id a test gives the "srv" persona's server.
const fakeSrvID = "srv"
