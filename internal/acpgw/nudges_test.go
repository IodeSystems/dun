package acpgw

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/dunconfig"
)

const nudgesDoc = `query { dun { v1 { nudges { settings { key value default source env min max } message } } } }`

const setNudgeDoc = `mutation($b: dun_NudgeSetRequestInput!) { dun { v1 {
  setNudge(body: $b) { settings { key value default source env min max } message }
} } }`

// GET and POST /nudges: the desk's "Sub-agents at once" sets and resets
// agents.max in dun's config.json through dun nudges' writer, keeping the
// file's other keys; the ops answer as the route does.
func TestNudgesRoute(t *testing.T) {
	dunHome := t.TempDir()
	t.Setenv("DUN_HOME", dunHome)
	t.Setenv("DUN_AGENTS_MAX", "")
	cfgPath := filepath.Join(dunHome, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"model":"m","nudges":{"jobs":{"max":12}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, hs := newTestServer(t)

	code, b := routePost(t, hs, "GET", "/nudges", "")
	if code != 200 || b != `{"settings":[{"key":"agents.max","value":2,"default":2,"source":"default","env":"DUN_AGENTS_MAX","min":1,"max":16}]}` {
		t.Fatalf("GET: %d %s", code, b)
	}
	sameJSON(t, "nudges", []byte(b), mustOp(t, hs, nudgesDoc, nil, "nudges"))

	code, b = routePost(t, hs, "POST", "/nudges", `{"key":"agents.max","value":4}`)
	if code != 200 || !strings.Contains(b, `"value":4,"default":2,"source":"file"`) || !strings.Contains(b, "saved agents.max = 4") {
		t.Fatalf("set 4: %d %s", code, b)
	}
	c := dunconfig.LoadConfigFile(cfgPath)
	if c.Nudges["agents"].Knobs["max"] != 4 || c.Nudges["jobs"].Knobs["max"] != 12 || c.Model != "m" {
		t.Fatalf("config.json after set: %+v", c)
	}

	for _, bad := range []string{`{"key":"agents.max","value":0}`, `{"key":"agents.max","value":17}`, `{"key":"jobs.max","value":3}`} {
		if code, b := routePost(t, hs, "POST", "/nudges", bad); code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", bad, code, b)
		}
	}
	rc, rmsg := routePost(t, hs, "POST", "/nudges", `{"key":"agents.max","value":17}`)
	if oc, omsg := opCode(t, hs, setNudgeDoc, map[string]any{"b": map[string]any{"key": "agents.max", "value": "17"}}); oc != rc || omsg != rmsg {
		t.Fatalf("setNudge 17: op %d %q, route %d %q", oc, omsg, rc, rmsg)
	}

	v := mustOp(t, hs, setNudgeDoc, map[string]any{"b": map[string]any{"key": "agents.max", "reset": true}}, "setNudge")
	if !strings.Contains(string(v), `"source":"default"`) || !strings.Contains(string(v), "removed agents.max") {
		t.Fatalf("setNudge reset: %s", v)
	}
	c = dunconfig.LoadConfigFile(cfgPath)
	if _, ok := c.Nudges["agents"]; ok || c.Nudges["jobs"].Knobs["max"] != 12 {
		t.Fatalf("config.json after reset: %+v", c.Nudges)
	}

	// The env var wins: shown as such, a set refused, a reset let through.
	t.Setenv("DUN_AGENTS_MAX", "6")
	if code, b := routePost(t, hs, "GET", "/nudges", ""); code != 200 || !strings.Contains(b, `"value":6,"default":2,"source":"env"`) {
		t.Fatalf("GET with the env: %d %s", code, b)
	}
	code, b = routePost(t, hs, "POST", "/nudges", `{"key":"agents.max","value":3}`)
	if code != http.StatusConflict || !strings.Contains(b, "DUN_AGENTS_MAX=6 is set in this host's environment") {
		t.Fatalf("set with the env: %d %s", code, b)
	}
	if _, ok := dunconfig.LoadConfigFile(cfgPath).Nudges["agents"]; ok {
		t.Fatal("a refused set wrote config.json")
	}
	if code, b := routePost(t, hs, "POST", "/nudges", `{"key":"agents.max","reset":true}`); code != 200 {
		t.Fatalf("reset with the env: %d %s", code, b)
	}
	if code, b := routePost(t, hs, "DELETE", "/nudges", ""); code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE: %d %s", code, b)
	}
}
