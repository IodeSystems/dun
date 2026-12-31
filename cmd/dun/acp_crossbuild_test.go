package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// The cross-build compat test for the bridge<->dund handshake (F15, spec
// sp_1m8r3qmtra2ywsj3s5fe7q; aw4 i_1m9bvbk8f81s44rjg89eeg): two real dun
// builds, one a protocol version ahead of the other, and the ACP bridge
// of each against the dund of the other.
//
// "old" is a real release, the newest pinned one (v0.22.0, which speaks
// protocol v1 and has the hello check: v0.18.0 on), as internal/testfixture
// fetched and verified it (on demand, into the user's cache). "new" is this tree's dun one protocol version
// past this tree's own (asNextProto: this test binary, playing dun with
// proto.Version+1): the bump a wire change comes with (proto/proto.go says
// when). That is the whole of what the handshake reads — the v on dund's
// hello reply (proto.CheckVersion) — so a bump with no frame changed is
// the wire change as the handshake sees it; a real one can only add frames
// the other side misreads, which is what the refusal is there to stop.
// Every release so far speaks v1, as does this tree, so no two real builds
// differ in protocol yet: the next version is this tree's code with the
// one number moved, not a stamped build of it, and the old side is what
// users run. It stays a version past the release when this tree bumps for
// real (this tree's own +1 is past every release's).
//
// The test:
//   - old bridge, old dund: a session opens (the control: the rig is wired,
//     so a refusal below is the handshake's and not the rig's);
//   - new bridge, old dund: session/new is refused, naming both builds and
//     both protocols, and nothing is created in dund;
//   - old bridge, new dund: the same;
//   - a client that never says hello (`dun dund sessions`): served by its
//     own build's dund, refused by the other's on its frames' v
//     (i_1m9c66z3d5ma102sf3frqf).
//
// It fails if the handshake catches nothing: a pair that opens a session
// across the versions is a failure, as is a refusal that is not the
// protocol's.
func TestCrossBuildHandshake(t *testing.T) {
	if testing.Short() {
		t.Skip("runs two dunds")
	}
	t.Parallel() // its own processes and env

	const oldBuild, oldV = crossRelease, 1 // the release's proto.Version (v0.22.0's proto/proto.go)
	newBuild, newV := version, proto.Version+1
	if newV <= oldV {
		t.Fatalf("the new build would speak v%d, not past the release's v%d", newV, oldV)
	}
	// The release is fetched once a machine (offline and not cached: a skip).
	oldExe, newExe := testfixture.Release(t, crossRelease), nextProtoDun(t)

	// The model an engine would reach: nothing here prompts, so anything is
	// answered with a short stop.
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer llm.Close()

	refusal := func(dundBuild string, dundV int, bridgeBuild string, bridgeV int) []string {
		return []string{
			fmt.Sprintf("dund (build %s) speaks protocol v%d", dundBuild, dundV),
			fmt.Sprintf("this dun agent (build %s) speaks v%d", bridgeBuild, bridgeV),
			"cannot work together",
		}
	}

	t.Run("old dund", func(t *testing.T) {
		d := startCrossDund(t, oldExe, llm.URL)
		if err := d.bridge(t, oldExe); err != nil {
			t.Fatalf("old bridge, old dund (the control): session/new: %v", err)
		}
		engines := len(engineInfos(d.engines()))
		if engines == 0 {
			t.Fatalf("the control's session made no engine in %s", d.engines())
		}
		wantCrossRefusal(t, "new bridge, old dund", d.bridge(t, newExe), refusal(oldBuild, oldV, newBuild, newV)...)
		if n := len(engineInfos(d.engines())); n != engines {
			t.Errorf("a refused bridge made a session: %d engines, was %d", n, engines)
		}
		// A client that never says hello (i_1m9c66z3d5ma102sf3frqf): the
		// old build's is served (the control), the new build's refused by
		// dund on its frames' v, naming the protocol dund speaks.
		if out, err := d.noHello(t, oldExe); err != nil {
			t.Fatalf("old client without hello, old dund (the control): %v\n%s", err, out)
		}
		out, err := d.noHello(t, newExe)
		wantNoHelloRefusal(t, "new client without hello, old dund", out, err, oldBuild, oldV, newV)
	})
	t.Run("new dund", func(t *testing.T) {
		d := startCrossDund(t, newExe, llm.URL)
		wantCrossRefusal(t, "old bridge, new dund", d.bridge(t, oldExe), refusal(newBuild, newV, oldBuild, oldV)...)
		if n := len(engineInfos(d.engines())); n != 0 {
			t.Errorf("a refused bridge made a session: %d engines", n)
		}
		out, err := d.noHello(t, oldExe)
		wantNoHelloRefusal(t, "old client without hello, new dund", out, err, newBuild, newV, oldV)
	})
}

// crossRelease is the old side: the newest pinned release.
const crossRelease = "v0.22.0"

// asNextProtoEnv makes this test binary dun, a protocol version past this
// tree's (TestMain): the new side of the handshake test.
const asNextProtoEnv = "DUN_TEST_NEXT_PROTO"

// asNextProto is dun with proto.Version one higher, for everything it
// runs: dund, the bridge, the client, and the engines dund starts (they
// are this binary too, with this environment).
func asNextProto() {
	proto.Version++
	asDun()
}

// nextProtoDun is a dun that runs asNextProto: a script that runs this
// test binary so, as a path a test can run as it runs any dun.
func nextProtoDun(t *testing.T) string {
	t.Helper()
	p, err := dunScript(t.TempDir(), asNextProtoEnv)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// noHello runs a client of exe's build that never sends hello against d:
// `dun dund sessions`, which sends its one command straight away.
func (d *crossDund) noHello(t *testing.T, exe string) (string, error) {
	t.Helper()
	cmd := exec.Command(exe, "dund", "--home", d.home, "sessions")
	cmd.Env = d.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// wantNoHelloRefusal: a hello-less client of protocol clientV failed, and
// dund (build dundBuild, protocol dundV) said why.
func wantNoHelloRefusal(t *testing.T, pair, out string, err error, dundBuild string, dundV, clientV int) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: served with no version check:\n%s", pair, out)
		return
	}
	for _, w := range []string{
		fmt.Sprintf("dund (build %s) speaks protocol v%d", dundBuild, dundV),
		fmt.Sprintf("is v%d", clientV),
		"hello",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("%s: the refusal lacks %q:\n%s", pair, w, out)
		}
	}
}

// wantCrossRefusal: err is the bridge's refusal of a dund, with words.
func wantCrossRefusal(t *testing.T, pair string, err error, words ...string) {
	t.Helper()
	var re *sdk.RequestError
	if !errors.As(err, &re) {
		t.Errorf("%s: the handshake caught nothing: session/new answered %v", pair, err)
		return
	}
	for _, w := range words {
		if !strings.Contains(re.Message, w) {
			t.Errorf("%s: the refusal %q lacks %q", pair, re.Message, w)
		}
	}
}

// crossDund is a dund one build runs, in a DUN_HOME of its own.
type crossDund struct {
	home string
	env  []string
	stop func() // SIGTERM to dund (which ends its engines), and the wait; once
	// kill is SIGKILL to dund alone, and the wait: its linked engines run
	// on, for the next dund to adopt.
	kill func()
}

func (d *crossDund) engines() string { return filepath.Join(d.home, "dund", "engines") }

// startCrossDund runs `exe dund serve [args]` in a new DUN_HOME and waits
// for its socket. Cleanup stops it (SIGTERM, which ends its engines), then kills by
// pid any engine left and any dund a bridge started in this home.
func startCrossDund(t *testing.T, exe, llmURL string, args ...string) *crossDund {
	t.Helper()
	home, err := os.MkdirTemp("", "dx") // short: socket paths
	if err != nil {
		t.Fatal(err)
	}
	d := startCrossDundIn(t, home, exe, llmURL, args...)
	t.Cleanup(func() { os.RemoveAll(home) })
	return d
}

// startCrossDundIn is startCrossDund in home, which it does not remove: a
// second dund on the same home after d.stop is a dund restart.
func startCrossDundIn(t *testing.T, home, exe, llmURL string, args ...string) *crossDund {
	t.Helper()
	return startCrossDundEnv(t, home, exe, llmURL, nil, args...)
}

// startCrossDundEnv is startCrossDundIn with more of dund's environment
// (its engines inherit it).
func startCrossDundEnv(t *testing.T, home, exe, llmURL string, more []string, args ...string) *crossDund {
	t.Helper()
	d := &crossDund{home: home, env: append(noGitEnv(), "DUN_HOME="+home, "HOME="+home, "XDG_RUNTIME_DIR="+home,
		"DUN_REGISTRY=off", "DUN_NO_AUTOBUILD=1", "DUN_NO_SELFUPDATE=1", "DUN_MEMORY=0", "DUN_CODE_SEARCH=0",
		"DUN_USER_RULES=0", "DUN_NO_BROWSER=1", "DUN_URL="+llmURL+"/v1", "DUN_MODEL=m",
		"DUN_LLM_KEY=k", "DUN_CHILD=", "DUN_DUND=", "INVOCATION_ID=", "XPC_SERVICE_NAME=")}
	d.env = append(d.env, more...)
	logPath := filepath.Join(home, "dund.test.log")
	logf, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600) // a restart's dund adds to it
	if err != nil {
		t.Fatal(err)
	}
	dund := exec.Command(exe, append([]string{"dund", "--home", home, "serve"}, args...)...)
	dund.Env = d.env
	dund.Stdout, dund.Stderr = logf, logf
	if err := dund.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = dund.Wait(); close(exited) }()
	var once sync.Once
	d.kill = func() {
		once.Do(func() {
			_ = dund.Process.Kill() // this test's own process, by its handle
			<-exited
		})
	}
	d.stop = func() {
		once.Do(func() {
			_ = dund.Process.Signal(syscall.SIGTERM)
			select {
			case <-exited:
			case <-time.After(30 * time.Second): // testlint:timer a stop grace before a kill, not a failure
				_ = dund.Process.Kill()
				<-exited
			}
		})
	}
	t.Cleanup(func() {
		d.stop()
		for _, info := range engineInfos(d.engines()) {
			_ = syscall.Kill(info.Pid, syscall.SIGKILL)
		}
		// A dund a bridge started (it found none listening): by the pid it
		// wrote, never one of another home.
		if b, err := os.ReadFile(filepath.Join(home, "dund.pid")); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 && pid != dund.Process.Pid {
				if syscall.Kill(pid, 0) == nil {
					t.Errorf("a bridge started its own dund (pid %d): the pair was not the one under test", pid)
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			}
		}
		logf.Close()
		if t.Failed() {
			b, _ := os.ReadFile(logPath)
			t.Logf("dund log:\n%s", b)
		}
	})
	sock := dundcli.Socket(home)
	testwait.Until(t, "dund to listen at "+sock, 0, func() bool {
		if c, err := net.Dial("unix", sock); err == nil {
			c.Close()
			return true
		}
		select {
		case <-exited:
			b, _ := os.ReadFile(logPath)
			t.Fatalf("dund exited before it listened:\n%s", b)
		default:
		}
		return false
	})
	return d
}

// bridge runs `exe acp` against d as an editor would — initialize, then
// session/new in a new project dir — and returns session/new's error. The
// bridge is stopped (stdin closed; killed by pid if it does not exit).
func (d *crossDund) bridge(t *testing.T, exe string) error {
	t.Helper()
	cmd := exec.Command(exe, "acp")
	cmd.Dir = t.TempDir()
	cmd.Env = d.env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &syncWriter{w: &stderr}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	defer func() {
		stdin.Close()
		select {
		case <-exited:
		case <-time.After(10 * time.Second): // testlint:timer a stop grace before a kill in cleanup, not a failure
			_ = cmd.Process.Kill()
			<-exited
		}
		if t.Failed() {
			t.Logf("%s acp stderr:\n%s", exe, stderr.String())
		}
	}()
	cc := sdk.NewClientSideConnection(crossEditor{}, stdin, stdout)
	cc.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	if _, err := cc.Initialize(ctx, sdk.InitializeRequest{ProtocolVersion: sdk.ProtocolVersionNumber}); err != nil {
		t.Fatalf("%s acp: initialize: %v", exe, err)
	}
	_, err = cc.NewSession(ctx, sdk.NewSessionRequest{Cwd: t.TempDir(), McpServers: []sdk.McpServer{}})
	return err
}

// syncWriter serializes writes to w: a process's stderr is copied in by a
// goroutine while a failing test may read it.
type syncWriter struct {
	mu sync.Mutex
	w  *strings.Builder
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// crossEditor is an editor that offers nothing: no files, no terminals, no
// answers. The handshake needs none.
type crossEditor struct{}

func (crossEditor) SessionUpdate(context.Context, sdk.SessionNotification) error { return nil }
func (crossEditor) RequestPermission(ctx context.Context, _ sdk.RequestPermissionRequest) (sdk.RequestPermissionResponse, error) {
	return sdk.RequestPermissionResponse{}, sdk.NewMethodNotFound("session/request_permission")
}
func (crossEditor) CompleteElicitation(context.Context, sdk.CompleteElicitationNotification) error {
	return nil
}
func (crossEditor) CreateElicitation(context.Context, sdk.CreateElicitationRequest) (sdk.CreateElicitationResponse, error) {
	return sdk.CreateElicitationResponse{}, sdk.NewMethodNotFound("elicitation/create")
}
func (crossEditor) ReadTextFile(context.Context, sdk.ReadTextFileRequest) (sdk.ReadTextFileResponse, error) {
	return sdk.ReadTextFileResponse{}, sdk.NewMethodNotFound("fs/read_text_file")
}
func (crossEditor) WriteTextFile(context.Context, sdk.WriteTextFileRequest) (sdk.WriteTextFileResponse, error) {
	return sdk.WriteTextFileResponse{}, sdk.NewMethodNotFound("fs/write_text_file")
}
func (crossEditor) CreateTerminal(context.Context, sdk.CreateTerminalRequest) (sdk.CreateTerminalResponse, error) {
	return sdk.CreateTerminalResponse{}, sdk.NewMethodNotFound("terminal/create")
}
func (crossEditor) KillTerminal(context.Context, sdk.KillTerminalRequest) (sdk.KillTerminalResponse, error) {
	return sdk.KillTerminalResponse{}, sdk.NewMethodNotFound("terminal/kill")
}
func (crossEditor) TerminalOutput(context.Context, sdk.TerminalOutputRequest) (sdk.TerminalOutputResponse, error) {
	return sdk.TerminalOutputResponse{}, sdk.NewMethodNotFound("terminal/output")
}
func (crossEditor) ReleaseTerminal(context.Context, sdk.ReleaseTerminalRequest) (sdk.ReleaseTerminalResponse, error) {
	return sdk.ReleaseTerminalResponse{}, sdk.NewMethodNotFound("terminal/release")
}
func (crossEditor) WaitForTerminalExit(context.Context, sdk.WaitForTerminalExitRequest) (sdk.WaitForTerminalExitResponse, error) {
	return sdk.WaitForTerminalExitResponse{}, sdk.NewMethodNotFound("terminal/wait_for_exit")
}

// noGitEnv is the environment without a GIT_* variable: a GIT_DIR or
// GIT_INDEX_FILE from a hook that runs the tests would aim git at the real
// repository.
func noGitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return env
}
