package acpgw

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/std/testwait"
)

// routePost is POST path with body's status and answer.
func routePost(t *testing.T, hs *httptest.Server, method, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, hs.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, strings.TrimSpace(string(b))
}

// opCode is an op's error status and words, or 200 and "".
func opCode(t *testing.T, hs *httptest.Server, doc string, vars map[string]any) (int, string) {
	t.Helper()
	_, msg, code := opFields(t, hs, doc, vars)
	return code, msg
}

const setupModelDoc = `mutation($b: dun_SetupModelRequestInput!) { dun { v1 { setupModel(body: $b) { ok provider url model keySet configured blessed gateway } } } }`
const editModelDoc = `mutation($b: dun_SetupModelRequestInput!) { dun { v1 { editModel(body: $b) { ok provider url model keySet configured blessed gateway } } } }`
const blessDoc = `mutation($b: dun_BlessRequestInput!) { dun { v1 { blessProvider(body: $b) { message provider { name blessed blessedModels } agent { name noZdr blessed } } } } }`

// setupModel, editModel and blessProvider save what /setup-model,
// /edit-model and /providers/bless save, and answer what they answer;
// their refusals are the routes', status for status. No key is answered.
func TestModelOpsEqualTheirRoutes(t *testing.T) {
	dunHome := t.TempDir()
	t.Setenv("DUN_HOME", dunHome)
	_, hs := newTestServer(t)
	const key = "sk-op-secret"

	in := map[string]any{"url": "https://api.example.com/v1", "key": key, "model": "m1"}
	v := mustOp(t, hs, setupModelDoc, map[string]any{"b": in}, "setupModel")
	if strings.Contains(string(v), key) {
		t.Fatalf("setupModel answered the key: %s", v)
	}
	if c := dunconfig.LoadConfig(); c.Model != "m1" || c.Key != key {
		t.Fatalf("saved: model %q, key set %v", c.Model, c.Key == key)
	}
	b, _ := json.Marshal(in)
	code, route := routePost(t, hs, "POST", "/setup-model", string(b))
	if code != 200 {
		t.Fatalf("/setup-model: %d %s", code, route)
	}
	sameJSON(t, "setupModel", []byte(route), v)
	for _, bad := range []map[string]any{{"url": "", "model": "m"}, {"url": "ftp://x", "model": "m"}, {"provider": "nope", "model": "m"}} {
		b, _ := json.Marshal(bad)
		rc, rmsg := routePost(t, hs, "POST", "/setup-model", string(b))
		if oc, omsg := opCode(t, hs, setupModelDoc, map[string]any{"b": bad}); oc != rc || omsg != rmsg {
			t.Fatalf("setupModel %v: op %d %q, route %d %q", bad, oc, omsg, rc, rmsg)
		}
	}

	name := dunconfig.LoadConfig().Provider
	edit := map[string]any{"provider": name, "model": "m2"}
	v = mustOp(t, hs, editModelDoc, map[string]any{"b": edit}, "editModel")
	if c := dunconfig.LoadConfig(); c.Model != "m2" || c.Key != key {
		t.Fatalf("edited: model %q, key kept %v", c.Model, c.Key == key)
	}
	b, _ = json.Marshal(edit)
	if code, route = routePost(t, hs, "POST", "/edit-model", string(b)); code != 200 {
		t.Fatalf("/edit-model: %d %s", code, route)
	}
	sameJSON(t, "editModel", []byte(route), v)
	// A new URL with no key: the saved key is not sent to it, either path.
	for _, bad := range []map[string]any{{"provider": name, "url": "https://other.example/v1", "model": "m3"}, {"model": "m"}, {"provider": "nope", "model": "m"}} {
		b, _ := json.Marshal(bad)
		rc, rmsg := routePost(t, hs, "POST", "/edit-model", string(b))
		if oc, omsg := opCode(t, hs, editModelDoc, map[string]any{"b": bad}); oc != rc || omsg != rmsg || rc == 200 {
			t.Fatalf("editModel %v: op %d %q, route %d %q", bad, oc, omsg, rc, rmsg)
		}
	}

	bl := map[string]any{"provider": name, "model": "m2", "blessed": true}
	v = mustOp(t, hs, blessDoc, map[string]any{"b": bl}, "blessProvider")
	if p, _ := dunconfig.LoadConfig().Named(name); len(p.BlessedModels) != 1 || p.BlessedModels[0] != "m2" {
		t.Fatalf("blessed: %+v", p.BlessedModels)
	}
	var ans blessAnswer
	if err := json.Unmarshal(v, &ans); err != nil || ans.Provider == nil || !strings.Contains(ans.Message, "blessed") {
		t.Fatalf("blessProvider: %v %s", err, v)
	}
	for _, bad := range []map[string]any{{"provider": "nope", "blessed": true}, {"provider": "", "blessed": true}, {"agent": "nope", "blessed": true}} {
		b, _ := json.Marshal(bad)
		rc, rmsg := routePost(t, hs, "POST", "/providers/bless", string(b))
		if oc, omsg := opCode(t, hs, blessDoc, map[string]any{"b": bad}); oc != rc || omsg != rmsg {
			t.Fatalf("blessProvider %v: op %d %q, route %d %q", bad, oc, omsg, rc, rmsg)
		}
	}
}

const hideDoc = `mutation($b: dun_HideArgsInput!) { dun { v1 { hideAgent(body: $b) { hidden turns } } } }`

// hideAgent, upgradeHost and modelCheck do what /host/hide, /host/upgrade
// and /host/model-check do.
func TestHostOpsEqualTheirRoutes(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	s, hs := newTestServer(t)
	s.Home = t.TempDir()

	v := mustOp(t, hs, hideDoc, map[string]any{"b": map[string]any{"id": "fake", "hidden": true}}, "hideAgent")
	if string(v) != `{"hidden":["fake"],"turns":"0"}` {
		t.Fatalf("hideAgent: %s", v)
	}
	if h := HiddenAgents(s.Home); len(h) != 1 || !h["fake"] {
		t.Fatalf("hidden: %v", h)
	}
	if code, b := routePost(t, hs, "POST", "/host/hide", `{"id":"fake","hidden":false}`); code != 200 || !strings.Contains(b, `"hidden":[]`) {
		t.Fatalf("/host/hide: %d %s", code, b)
	}
	rc, rmsg := routePost(t, hs, "POST", "/host/hide", `{"id":"nope","hidden":true}`)
	if oc, omsg := opCode(t, hs, hideDoc, map[string]any{"b": map[string]any{"id": "nope", "hidden": true}}); oc != rc || rc != 200 || !strings.Contains(rmsg, `"hidden":["nope"]`) {
		t.Fatalf("hideAgent nope: op %d %q, route %d %q", oc, omsg, rc, rmsg)
	}

	up := `mutation { dun { v1 { upgradeHost { upgrade { state } } } } }`
	rc, rmsg = routePost(t, hs, "POST", "/host/upgrade", "")
	if oc, omsg := opCode(t, hs, up, nil); oc != rc || omsg != rmsg || rc != http.StatusConflict {
		t.Fatalf("upgradeHost with no timer: op %d %q, route %d %q", oc, omsg, rc, rmsg)
	}
	ran := make(chan struct{}, 2)
	s.EnableUpdates(&Updates{RunSelf: func() error { ran <- struct{}{}; return nil }})
	if v := mustOp(t, hs, up, nil, "upgradeHost"); !strings.Contains(string(v), `"state":"`) {
		t.Fatalf("upgradeHost: %s", v)
	}
	testwait.Recv(t, "the upgrade, with no turn in flight", 0, ran)

	// The provider sees the key the op sent, as the route's.
	var auth []string
	prov := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"a"},{"id":"b"}]}`))
	}))
	t.Cleanup(prov.Close)
	check := `query($u: String!, $k: String) { dun { v1 { modelCheck(url: $u, key: $k) { ok refused models error } } } }`
	for _, k := range []string{"good", "bad"} {
		v := mustOp(t, hs, check, map[string]any{"u": prov.URL, "k": k}, "modelCheck")
		code, b := routePost(t, hs, "POST", "/host/model-check", `{"url":"`+prov.URL+`","key":"`+k+`"}`)
		if code != 200 {
			t.Fatalf("/host/model-check: %d %s", code, b)
		}
		sameJSON(t, "modelCheck "+k, []byte(b), v)
	}
	if len(auth) != 4 || auth[0] != "Bearer good" || auth[2] != "Bearer bad" {
		t.Fatalf("the provider saw: %v", auth)
	}
}

const agentsActDoc = `mutation($b: dun_AgentActInput) { dun { v1 {
  d: setDefaultAgent(body: $b) { default: defaultAgent agents { name default } }
} } }`

// setDefaultAgent, followAgent, refreshAgents and installDun do what
// POST /agents/<act> does; refusals are the route's.
func TestAgentOpsEqualTheirRoutes(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	uh, home := t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	other := filepath.Join(uh, "other")
	fakeBin(t, bin, "dun", fakeDunEnv("v0.19.0-27-g9ae9b170", ""))
	fakeBin(t, other, "dun", fakeDunEnv("v0.20.0", ""))
	g := newDetGW(t, Config{}, home, uh, bin+":"+other, nil)

	f := mustFields(t, g.hs, agentsActDoc, map[string]any{"b": map[string]any{"id": "dun.other"}})
	var d struct {
		Default string `json:"default"`
	}
	if err := json.Unmarshal(f["d"], &d); err != nil || d.Default != "dun.other" {
		t.Fatalf("setDefaultAgent: %v %s", err, f["d"])
	}
	if a := g.agents(t); a.Default != "dun.other" || a.Agents[0].Name != "dun.other" {
		t.Fatalf("/agents after the op: %+v", a)
	}
	for _, c := range []struct{ op, act, body string }{
		{"setDefaultAgent", "default", `{"id":"nope"}`},
		{"followAgent", "follow", `{"id":"nope"}`},
		{"installDun", "install", `{"kind":"claude"}`},
		{"installDun", "install", `{"kind":"dun"}`}, // no release to install from: 409
	} {
		rc, rmsg := routePost(t, g.hs, "POST", "/agents/"+c.act, c.body)
		var b map[string]any
		_ = json.Unmarshal([]byte(c.body), &b)
		oc, omsg := opCode(t, g.hs, `mutation($b: dun_AgentActInput) { dun { v1 { `+c.op+`(body: $b) { host } } } }`, map[string]any{"b": b})
		if oc != rc || omsg != rmsg || rc == 200 {
			t.Fatalf("%s %s: op %d %q, route %d %q", c.op, c.body, oc, omsg, rc, rmsg)
		}
	}
	for _, op := range []string{"refreshAgents", "followAgent"} {
		v := mustOp(t, g.hs, `mutation($b: dun_AgentActInput) { dun { v1 { `+op+`(body: $b) { defaultAgent agents { name } } } } }`, map[string]any{"b": map[string]any{"id": "dun.other"}}, op)
		if !strings.Contains(string(v), `"defaultAgent":"dun.other"`) {
			t.Fatalf("%s: %s", op, v)
		}
	}

	// Detection off: the route's 404, either path.
	_, hs := newTestServer(t)
	rc, rmsg := routePost(t, hs, "POST", "/agents/refresh", "")
	if oc, omsg := opCode(t, hs, `mutation { dun { v1 { refreshAgents { host } } } }`, nil); oc != rc || omsg != rmsg || rc != http.StatusNotFound {
		t.Fatalf("detection off: op %d %q, route %d %q", oc, omsg, rc, rmsg)
	}
}
