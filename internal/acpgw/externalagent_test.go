package acpgw

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/isoprofile"
)

// externalServer serves the fake agent as an agent other than dun (its
// initialize names it "fake"), with the profile gate on and the ZDR check
// reading dun's blessed_agents from a config of its own.
func externalServer(t *testing.T) (*Server, *httptest.Server, *fakeSysLog, []byte) {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Env: map[string]string{fakeAgentEnv: "1"}}}}
	s := NewServer(cfg, "tok", t.Logf)
	s.Home = t.TempDir()
	log := &fakeSysLog{st: &acpsys.LogState{Settings: map[string][]byte{},
		Members: []acpsys.Member{{Kind: acpsys.KindDevice, Key: []byte("device-key"), Name: "laptop"}}}}
	hostKey := []byte("0123456789abcdef0123456789abcdef")
	s.EnableProfiles(log, hostKey)
	s.EnableAgentData(func(id string) bool { return dunconfig.LoadConfig().AgentBlessed(id) })
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	return s, hs, log, hostKey
}

func zdrRefusal(t *testing.T, g got) (int, agentZDRAsk) {
	t.Helper()
	var e struct {
		Code int         `json:"code"`
		Data agentZDRAsk `json:"data"`
	}
	if json.Unmarshal(g.Error, &e) != nil {
		t.Fatalf("no error: %s %s", g.Result, g.Error)
	}
	return e.Code, e.Data
}

func postBless(t *testing.T, hs *httptest.Server, path string, body any) *http.Response {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", hs.URL+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// An agent other than dun is a pick without ZDR: a start without the
// person's yes is refused, one with it goes, and once blessed (POST
// /providers/bless {"agent"}) it goes unasked, marked "no ZDR · blessed"
// on /agents.
func TestExternalAgentStartIsAPickWithoutZDR(t *testing.T) {
	s, hs, _, _ := externalServer(t)
	d := dial(t, hs)
	d.init()
	newWith := func(meta map[string]any) got {
		p := map[string]any{"cwd": "/tmp", "mcpServers": []any{}}
		if meta != nil {
			p["_meta"] = map[string]any{"dun": meta}
		}
		id := d.request("session/new", p)
		g, _ := d.until("session/new answer", isResponse(id))
		return g
	}
	code, ask := zdrRefusal(t, newWith(nil))
	if code != codeAgentZDR || ask.Need != "zdr_confirmation" || ask.Agent != "fake" || ask.NoZDR != datapolicy.NoZDRMark || ask.Warn == "" {
		t.Fatalf("unconfirmed: %d %+v", code, ask)
	}
	if g := newWith(map[string]any{"withoutZdr": true}); g.Error != nil {
		t.Fatalf("the person's yes: %s", g.Error)
	}

	agents := func() AgentInfo {
		for _, a := range s.agentsAnswer(t.Context()).Agents {
			if a.Name == "fake" {
				return a
			}
		}
		t.Fatal("no fake on /agents")
		return AgentInfo{}
	}
	if a := agents(); a.NoZDR != datapolicy.NoZDRMark || a.Blessed || a.Warn == "" {
		t.Fatalf("/agents, not blessed: %+v", a)
	}
	resp := postBless(t, hs, "/providers/bless", map[string]any{"agent": "fake", "blessed": true})
	var ans blessAnswer
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&ans) != nil || ans.Agent == nil || !ans.Agent.Blessed || ans.Agent.NoZDR != datapolicy.NoZDRBlessedMark {
		t.Fatalf("bless the agent: %d %+v", resp.StatusCode, ans)
	}
	if a := agents(); a.NoZDR != datapolicy.NoZDRBlessedMark || !a.Blessed {
		t.Fatalf("/agents, blessed: %+v", a)
	}
	if g := newWith(nil); g.Error != nil {
		t.Fatalf("blessed: starts unasked: %s", g.Error)
	}
	if resp := postBless(t, hs, "/providers/bless", map[string]any{"agent": "fake", "blessed": false}); resp.StatusCode != 200 {
		t.Fatalf("unbless: %d", resp.StatusCode)
	}
	if code, _ := zdrRefusal(t, newWith(nil)); code != codeAgentZDR {
		t.Fatal("unblessed: asked again")
	}
	if resp := postBless(t, hs, "/providers/bless", map[string]any{"agent": "nope", "blessed": true}); resp.StatusCode != 404 {
		t.Fatalf("an agent not served: %d", resp.StatusCode)
	}
}

// dun's own sessions are not asked about: its models are.
func TestDunAgentStartIsNotAsked(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Env: map[string]string{fakeAgentEnv: "1"}, Dun: &yes}}}, "tok", t.Logf)
	s.Home = t.TempDir()
	s.EnableAgentData(func(string) bool { return false })
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	d := dial(t, hs)
	d.init()
	d.newSession()
	for _, a := range s.agentsAnswer(t.Context()).Agents {
		if a.NoZDR != "" {
			t.Fatalf("dun is marked: %+v", a)
		}
	}
	if resp := postBless(t, hs, "/providers/bless", map[string]any{"agent": "fake", "blessed": true}); resp.StatusCode != 400 {
		t.Fatalf("blessing dun as an agent: %d", resp.StatusCode)
	}
}

// Under a minimum, an agent other than dun runs at none: starting one is
// a loosening, confirmed with the passkey or the code as a dun session's
// is, used once; a ZDR refusal comes first and spends no confirmation;
// the Security window lists the session with who confirmed it.
func TestExternalAgentUnderAMinimum(t *testing.T) {
	s, hs, log, hostKey := externalServer(t)
	host := acpsys.HostID(hostKey)
	log.set(isoprofile.HostSubject(host), stamp(t, "secure"))
	d := dial(t, hs)
	d.init()
	newAt := func(meta map[string]any) got {
		id := d.request("session/new", map[string]any{"cwd": "/tmp", "mcpServers": []any{}, "_meta": map[string]any{"dun": meta}})
		g, _ := d.until("session/new answer", isResponse(id))
		return g
	}
	code, ask := refusal(t, newAt(map[string]any{"withoutZdr": true, "profile": "paranoid"}))
	if code != codeProfileConfirm || ask.Agent != "fake" || ask.Profile != "" || ask.Session != "" || ask.Minimum != isoprofile.Ref(stamp(t, "secure")) {
		t.Fatalf("a start below the minimum, whatever profile it names: %d %+v", code, ask)
	}
	l := ask.Loosening
	l.Request = "ext-1"
	log.approve(ask.Subject, l)
	if code, _ := zdrRefusal(t, newAt(map[string]any{"profileApproval": "ext-1"})); code != codeAgentZDR {
		t.Fatalf("the ZDR question first: %d", code)
	}
	g := newAt(map[string]any{"withoutZdr": true, "profileApproval": "ext-1"})
	if g.Error != nil {
		t.Fatalf("both confirmed: %s", g.Error)
	}
	var r struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(g.Result, &r)
	if code, _ := refusal(t, newAt(map[string]any{"withoutZdr": true, "profileApproval": "ext-1"})); code != codeProfileConfirm {
		t.Fatal("a confirmation is used once")
	}
	found := false
	for _, row := range s.profilesState().Sessions {
		if row.Session == r.SessionID {
			found = row.Below && row.External && row.Profile == isoprofile.NoneName && row.By == "laptop"
		}
	}
	if !found {
		t.Fatalf("the Security window's list: %+v", s.profilesState().Sessions)
	}
}

// With no minimum, starting one asks only the ZDR question.
func TestExternalAgentNoMinimum(t *testing.T) {
	_, hs, _, _ := externalServer(t)
	d := dial(t, hs)
	d.init()
	id := d.request("session/new", map[string]any{"cwd": "/tmp", "mcpServers": []any{}, "_meta": map[string]any{"dun": map[string]any{"withoutZdr": true}}})
	if g, _ := d.until("session/new answer", isResponse(id)); g.Error != nil {
		t.Fatalf("no minimum: %s", g.Error)
	}
}
