package acpgw

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/isolation"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/sandbox"
)

// fakeSysLog is a system's log the test writes: settings, and approved
// changes as a host would have them.
type fakeSysLog struct {
	mu      sync.Mutex
	st      *acpsys.LogState
	entries []acpsys.Change
}

func (f *fakeSysLog) LogState() *acpsys.LogState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st
}

func (f *fakeSysLog) LogCopy() *acpsys.LogCopy {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &acpsys.LogCopy{Entries: append([]acpsys.Change(nil), f.entries...)}
}

func (f *fakeSysLog) set(subject string, v any) {
	b, _ := json.Marshal(v)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.st.Settings[subject] = b
}

// approve adds an approved confirmation, signed by the device.
func (f *fakeSysLog) approve(subject string, l sandbox.Loosening) {
	b, _ := json.Marshal(l)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = append(f.entries, acpsys.Change{Op: acpsys.OpSet, Subject: subject, Value: b, By: []byte("device-key"),
		Approvals: []acpsys.Approval{{Method: acpsys.ApproveTOTP, Host: []byte("host-key")}}})
}

func sandboxServer(t *testing.T) (*Server, *httptest.Server, *fakeSysLog, []byte) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	cfg := Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Env: map[string]string{fakeAgentEnv: "1"}, Dun: &yes}}}
	s := NewServer(cfg, "tok", t.Logf)
	s.Home = t.TempDir()
	log := &fakeSysLog{st: &acpsys.LogState{Settings: map[string][]byte{},
		Members: []acpsys.Member{{Kind: acpsys.KindDevice, Key: []byte("device-key"), Name: "laptop"}}}}
	hostKey := []byte("0123456789abcdef0123456789abcdef")
	s.EnableSandboxes(log, hostKey)
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	return s, hs, log, hostKey
}

func stamp(t *testing.T, ref string) sandbox.Stamp {
	t.Helper()
	s, err := sandbox.Lookup(ref)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// refusal is a JSON-RPC error's code and data.
func refusal(t *testing.T, g got) (int, sandboxAsk) {
	t.Helper()
	var e struct {
		Code int        `json:"code"`
		Data sandboxAsk `json:"data"`
	}
	if json.Unmarshal(g.Error, &e) != nil {
		t.Fatalf("no error: %s %s", g.Result, g.Error)
	}
	return e.Code, e.Data
}

// The minimum is the stricter of the system's and the host's; a new
// session that names none starts at it; one below it is refused without
// the person's confirmation, goes with it (once), and the Security
// window lists it with who confirmed it.
func TestSandboxMinimumAndConfirmation(t *testing.T) {
	t.Parallel()
	s, hs, log, hostKey := sandboxServer(t)
	host := acpsys.HostID(hostKey)
	log.set(sandbox.SystemSubject, stamp(t, "balanced"))
	log.set(sandbox.HostSubject(host), stamp(t, "secure"))
	d := dial(t, hs)
	d.init()

	sid := d.newSession()
	opened := strings.Join(texts(d.promptAll(sid, "opened")), "")
	if !strings.Contains(opened, `"sandbox":"secure@`) {
		t.Fatalf("a new session starts at the minimum: %s", opened)
	}

	newAt := func(meta map[string]any) got {
		id := d.request("session/new", map[string]any{"cwd": "/tmp", "mcpServers": []any{}, "_meta": map[string]any{"dun": meta}})
		g, _ := d.until("session/new answer", isResponse(id))
		return g
	}
	code, ask := refusal(t, newAt(map[string]any{"sandbox": "open"}))
	if code != codeSandboxConfirm || ask.Need != "sandbox_confirmation" || ask.Subject != sandbox.LoosenSubject(host) ||
		ask.Sandbox != sandbox.Ref(stamp(t, "open")) || ask.Minimum != sandbox.Ref(stamp(t, "secure")) {
		t.Fatalf("below the minimum, unconfirmed: %d %+v", code, ask)
	}
	if want := sandbox.Widens(stamp(t, "secure"), stamp(t, "open")); len(ask.Widens) == 0 || !slices.Equal(ask.Widens, want) {
		t.Fatalf("what the loosening widens: %v, want %v", ask.Widens, want)
	}
	if g := newAt(map[string]any{"sandbox": "paranoid"}); g.Error != nil {
		t.Fatalf("tightening is free: %s", g.Error)
	}

	l := ask.Loosening
	l.Request = "req-1"
	log.approve(ask.Subject, l)
	g := newAt(map[string]any{"sandbox": "open", "sandboxApproval": "req-1"})
	if g.Error != nil {
		t.Fatalf("confirmed: %s", g.Error)
	}
	var r struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(g.Result, &r)
	if code, _ := refusal(t, newAt(map[string]any{"sandbox": "open", "sandboxApproval": "req-1"})); code != codeSandboxConfirm {
		t.Fatal("a confirmation is used once")
	}
	other := l
	other.Request, other.Sandbox = "req-2", sandbox.Ref(stamp(t, "loose"))
	log.approve(ask.Subject, other)
	if code, _ := refusal(t, newAt(map[string]any{"sandbox": "open", "sandboxApproval": "req-2"})); code != codeSandboxConfirm {
		t.Fatal("a confirmation of loose is not one of open")
	}
	// The keys before 2026-12-17 ("profile" naming a sandbox,
	// "profileApproval") are read.
	if code, old := refusal(t, newAt(map[string]any{"profile": "open"})); code != codeSandboxConfirm || old.Sandbox != sandbox.Ref(stamp(t, "open")) {
		t.Fatalf("the old key's sandbox: %d %+v", code, old)
	}
	oldL := l
	oldL.Request = "req-3"
	log.approve(ask.Subject, oldL)
	if g := newAt(map[string]any{"profile": "open", "profileApproval": "req-3"}); g.Error != nil {
		t.Fatalf("confirmed with the old keys: %s", g.Error)
	}

	ans := s.sandboxesState()
	if ans.Effective != stamp(t, "secure") || !ans.System || len(ans.Sandboxes) != 5 {
		t.Fatalf("sandboxes: %+v", ans)
	}
	found := false
	for _, row := range ans.Sessions {
		if row.Session == r.SessionID {
			found = row.By == "laptop" && row.Method == acpsys.ApproveTOTP
		}
	}
	if !found {
		t.Fatalf("the confirmed session, with who confirmed it: %+v", ans.Sessions)
	}
	req, _ := http.NewRequest("GET", hs.URL+"/host/sandboxes", nil)
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /host/sandboxes: %v %v", resp, err)
	}
	resp.Body.Close()
}

// A new session that names no sandbox starts at the host's default, else
// the system's, else the minimum; a default below the minimum gives the
// minimum. A named sandbox wins: looser than the default but at or above
// the minimum, it asks nothing.
func TestSandboxDefault(t *testing.T) {
	t.Parallel()
	s, hs, log, hostKey := sandboxServer(t)
	host := acpsys.HostID(hostKey)
	d := dial(t, hs)
	d.init()
	startsAt := func(want string) {
		t.Helper()
		sid := d.newSession()
		opened := strings.Join(texts(d.promptAll(sid, "opened")), "")
		if !strings.Contains(opened, `"sandbox":"`+sandbox.Ref(stamp(t, want))+`"`) {
			t.Fatalf("a new session starts at %s: %s", want, opened)
		}
		if got := s.sandboxesState().Start; got != stamp(t, want) {
			t.Fatalf("/host/sandboxes start %v, want %s", got, want)
		}
	}
	log.set(sandbox.SystemSubject, stamp(t, "open"))
	startsAt("open")
	log.set(sandbox.SystemDefaultSubject, stamp(t, "secure"))
	startsAt("secure")
	log.set(sandbox.HostDefaultSubject(host), stamp(t, "paranoid"))
	startsAt("paranoid")
	log.set(sandbox.HostSubject(host), stamp(t, "balanced"))
	log.set(sandbox.HostDefaultSubject(host), stamp(t, "loose"))
	startsAt("balanced") // the host's default is below its minimum

	ans := s.sandboxesState()
	if ans.Default.Host != stamp(t, "loose") || ans.Default.System != stamp(t, "secure") ||
		ans.Subjects.SystemDefault != "sandbox.default" || ans.Subjects.HostDefault != sandbox.HostDefaultSubject(host) {
		t.Fatalf("defaults: %+v", ans)
	}
	log.set(sandbox.HostDefaultSubject(host), stamp(t, "paranoid"))
	id := d.request("session/new", map[string]any{"cwd": "/tmp", "mcpServers": []any{}, "_meta": map[string]any{"dun": map[string]any{"sandbox": "balanced"}}})
	if g, _ := d.until("session/new answer", isResponse(id)); g.Error != nil {
		t.Fatalf("looser than the default, at the minimum: asks nothing: %s", g.Error)
	}
	id = d.request("session/new", map[string]any{"cwd": "/tmp", "mcpServers": []any{}, "_meta": map[string]any{"dun": map[string]any{"sandbox": "open"}}})
	g, _ := d.until("session/new answer", isResponse(id))
	if code, _ := refusal(t, g); code != codeSandboxConfirm {
		t.Fatal("below the minimum still asks")
	}
}

// Widening a running session needs the person's confirmation even with
// no minimum; tightening it does not.
func TestSandboxWideningMidSession(t *testing.T) {
	t.Parallel()
	_, hs, log, hostKey := sandboxServer(t)
	d := dial(t, hs)
	d.init()
	sid := d.newSession()
	d.promptAll(sid, "config") // the fake's options: the sandbox at secure
	set := func(value, approval string) got {
		p := map[string]any{"sessionId": sid, "configId": "sandbox", "value": value}
		if approval != "" {
			p["_meta"] = map[string]any{"dun": map[string]any{"sandboxApproval": approval}}
		}
		id := d.request("session/set_config_option", p)
		g, _ := d.until("set answer", isResponse(id))
		return g
	}
	code, ask := refusal(t, set("open", ""))
	if code != codeSandboxConfirm || ask.Session != sid || ask.From != sandbox.Ref(stamp(t, "secure")) {
		t.Fatalf("widening, unconfirmed: %d %+v", code, ask)
	}
	l := ask.Loosening
	l.Request = "w-1"
	log.approve(sandbox.LoosenSubject(acpsys.HostID(hostKey)), l)
	if g := set("open", "w-1"); g.Error != nil {
		t.Fatalf("confirmed widening: %s", g.Error)
	}
	if g := set("paranoid", ""); g.Error != nil {
		t.Fatalf("tightening is free: %s", g.Error)
	}
}

func texts(gs []got) []string {
	var out []string
	for _, g := range gs {
		out = append(out, chunkText(g))
	}
	return out
}

// open to none widens only what a sandboxed box always carries (agentkit's
// CompareProfiles, by content): the refusal's widens and its words say
// those dimensions.
func TestNoSandboxBelowOpenWidensWhatOpenDenies(t *testing.T) {
	t.Parallel()
	_, hs, log, hostKey := sandboxServer(t)
	log.set(sandbox.HostSubject(acpsys.HostID(hostKey)), stamp(t, "open"))
	d := dial(t, hs)
	d.init()
	id := d.request("session/new", map[string]any{"cwd": "/tmp", "mcpServers": []any{}, "_meta": map[string]any{"dun": map[string]any{"sandbox": "none"}}})
	g, _ := d.until("session/new answer", isResponse(id))
	code, ask := refusal(t, g)
	want := sandbox.Widens(stamp(t, "open"), sandbox.None)
	if code != codeSandboxConfirm || len(want) == 0 || !slices.Equal(ask.Widens, want) || slices.Equal(want, isolation.ProfileDimensions) {
		t.Fatalf("open to none: %d widens %v, want %v", code, ask.Widens, want)
	}
	var e struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(g.Error, &e)
	if !strings.Contains(e.Message, "it widens "+strings.Join(want, ", ")) {
		t.Fatalf("the words: %s", e.Message)
	}
}
