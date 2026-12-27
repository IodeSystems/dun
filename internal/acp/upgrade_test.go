package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
)

func init() { exitSettle = 20 * time.Millisecond }

// The bridge says hello with its build first on every link: at
// session/new, and again on the link a dund restart makes.
func TestHelloSentOnEachLink(t *testing.T) {
	r := newRig(t)
	r.d.hellos = make(chan proto.Hello, 8)
	r.newSession()
	select {
	case h := <-r.d.hellos:
		if h.Version != "test" {
			t.Errorf("hello: %+v", h)
		}
	default:
		t.Fatal("no hello at session/new")
	}
	r.d.restart("e2", nil)
	select {
	case h := <-r.d.hellos:
		if h.Version != "test" {
			t.Errorf("reconnect hello: %+v", h)
		}
	case <-testwait.After(t):
		t.Fatal("no hello on the reconnect")
	}
}

// wantRefusal: err is the editor's error, its message the words.
func wantRefusal(t *testing.T, err error, words ...string) {
	t.Helper()
	var re *sdk.RequestError
	if !errors.As(err, &re) {
		t.Fatalf("want a request error, got %v", err)
	}
	for _, w := range words {
		if !strings.Contains(re.Message, w) {
			t.Errorf("message %q lacks %q", re.Message, w)
		}
	}
}

// A dund of another protocol version, or one too old to answer hello, is
// refused at session/new with why in the error's message, and nothing
// else is sent to it.
func TestIncompatibleDundRefused(t *testing.T) {
	for _, c := range []struct {
		name  string
		set   func(*fakeDund)
		words []string
	}{
		{"protocol", func(f *fakeDund) { f.protoV, f.build = proto.Version+1, "v9" }, []string{"build v9", "cannot work together", "kill $(cat"}},
		{"pre-hello", func(f *fakeDund) { f.preHello = true }, []string{"older build", "kill $(cat"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			r.d.set(c.set)
			_, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
			wantRefusal(t, err, c.words...)
			select {
			case cr := <-r.d.creates:
				t.Errorf("a refused dund got a create: %+v", cr)
			default:
			}
		})
	}
}

// dund restarts into another protocol while a prompt runs: the prompt
// fails with why, the next prompt too; once dund speaks this protocol
// again (the person restarted it), the next prompt goes through.
func TestIncompatibleAfterRestart(t *testing.T) {
	r, sid, ch := restartRig(t)
	r.d.set(func(f *fakeDund) { f.protoV = proto.Version + 1 })
	r.d.restart("e2", nil)
	res := waitPrompt(t, ch)
	wantRefusal(t, res.err, "cannot work together")
	_, err := r.cc.Prompt(context.Background(), sdk.PromptRequest{SessionId: sid, Prompt: []sdk.ContentBlock{sdk.TextBlock("again")}})
	wantRefusal(t, err, "cannot work together")

	r.d.set(func(f *fakeDund) { f.protoV = 0 })
	ch = r.prompt(sid, "now")
	if c := r.d.next(); c.Type != "user" || c.Payload.(*proto.User).Content != "now" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.UserEcho{ID: "m2", Content: "now"}, &proto.Turn{Kind: "user"}, &proto.Done{})
	if res := waitPrompt(t, ch); res.err != nil || res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt after dund came back: %+v", res)
	}
}

// served reports whether Serve returned within d (a window: 0 waits to the
// test's deadline instead).
func served(t *testing.T, r *rig, d time.Duration) bool {
	var window <-chan time.Time
	if d > 0 {
		window = time.After(d) // testlint:timer a window: Serve does not return within it
	}
	select {
	case <-r.served:
		return true
	case <-window:
		return false
	case <-testwait.After(t):
		return false
	}
}

// dund comes back as another build, the bridge not started with
// --exit-on-upgrade: it keeps serving, and the next prompt says to restart
// the agent.
func TestUpgradeNoteWithoutExit(t *testing.T) {
	r := newRig(t)
	r.d.subscribes = make(chan proto.Subscribe, 8)
	sid := r.newSession()
	<-r.d.subscribes
	r.d.set(func(f *fakeDund) { f.build = "v2" })
	r.d.restart("e2", nil)
	resubscribed(t, r)
	if served(t, r, 200*time.Millisecond) {
		t.Fatal("the bridge exited without --exit-on-upgrade")
	}
	ch := r.prompt(sid, "hi")
	r.ed.waitSaid(t, "dund now runs build v2; this dun agent is build test")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "hi"}, &proto.Turn{Kind: "user"}, &proto.Done{})
	waitPrompt(t, ch)
}

// With --exit-on-upgrade, dund's "restarting" broadcast to another build
// ends Serve at once when no prompt runs.
func TestUpgradeExitsWhenIdle(t *testing.T) {
	r := newRigOpts(t, sdk.ClientCapabilities{}, Options{ExitOnUpgrade: true})
	r.d.subscribes = make(chan proto.Subscribe, 8)
	r.newSession()
	<-r.d.subscribes
	r.barrier() // the snapshot is handled
	r.d.broadcast(&proto.UpgradeStatus{State: "restarting", Version: "v2"})
	if !served(t, r, 0) {
		t.Fatal("the idle bridge did not exit on dund's upgrade")
	}
}

// A "pending" upgrade, or one to this bridge's own build, is no reason to
// exit.
func TestUpgradeToOwnBuildStays(t *testing.T) {
	r := newRigOpts(t, sdk.ClientCapabilities{}, Options{ExitOnUpgrade: true})
	r.d.subscribes = make(chan proto.Subscribe, 8)
	r.newSession()
	<-r.d.subscribes
	r.barrier() // the snapshot is handled
	r.d.broadcast(&proto.UpgradeStatus{State: "pending", Version: "v2"})
	r.d.broadcast(&proto.UpgradeStatus{State: "restarting", Version: "test"})
	if served(t, r, 300*time.Millisecond) {
		t.Fatal("the bridge exited")
	}
}

// With --exit-on-upgrade and a prompt running, the bridge says the note in
// that turn and exits only once the prompt is answered.
func TestUpgradeExitWaitsForPrompt(t *testing.T) {
	r := newRigOpts(t, sdk.ClientCapabilities{}, Options{ExitOnUpgrade: true})
	r.d.subscribes = make(chan proto.Subscribe, 8)
	sid := r.newSession()
	<-r.d.subscribes
	ch := r.prompt(sid, "go")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "go"}, &proto.Turn{Kind: "user"}, &proto.Token{Text: "working"})
	r.d.broadcast(&proto.UpgradeStatus{State: "restarting", Version: "v2"})
	r.ed.waitSaid(t, "exits by itself once no prompt is running")
	if served(t, r, 300*time.Millisecond) {
		t.Fatal("the bridge exited with a prompt running")
	}
	r.d.emit(&proto.Done{})
	if res := waitPrompt(t, ch); res.err != nil || res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	if !served(t, r, 0) {
		t.Fatal("the bridge did not exit once the prompt was answered")
	}
}

// The bridge's hello against a real dund server: the reply's v is this
// build's, and its payload decodes strictly (every field dund writes is
// one the bridge's proto struct holds). proto.Strict is not used: it is a
// global the rigs' leftover goroutines read.
func TestHelloAgainstDund(t *testing.T) {
	svc, err := dund.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	sock := filepath.Join(t.TempDir(), "dund.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := dund.NewServer(svc, func(net.Conn) (string, error) { return "alice", nil })
	srv.SetBuild("v-real", "/bin/dund", nil)
	go srv.Serve(ln)
	t.Cleanup(func() { ln.Close() })
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	l := newLink(c)
	defer l.close()
	if b, err := l.hello("test"); err != nil || b != "v-real" {
		t.Fatalf("hello: %q, %v", b, err)
	}

	raw, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	cmd, _ := json.Marshal(proto.NewCommand("h", &proto.Hello{Version: "test"}))
	if _, err := raw.Write(append(cmd, '\n')); err != nil {
		t.Fatal(err)
	}
	_ = raw.SetReadDeadline(testwait.Deadline(t))
	sc := bufio.NewScanner(raw)
	for sc.Scan() {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		if string(m["re"]) != `"h"` {
			continue
		}
		if string(m["v"]) != strconv.Itoa(proto.Version) || string(m["type"]) != `"hello"` {
			t.Fatalf("reply: %s", sc.Bytes())
		}
		for _, k := range []string{"v", "session", "seq", "epoch", "ts", "type", "re", "replayed"} {
			delete(m, k)
		}
		rest, _ := json.Marshal(m)
		d := json.NewDecoder(bytes.NewReader(rest))
		d.DisallowUnknownFields()
		var r proto.HelloReply
		if err := d.Decode(&r); err != nil {
			t.Fatalf("strict decode of %s: %v", rest, err)
		}
		return
	}
	t.Fatalf("no hello reply: %v", sc.Err())
}
