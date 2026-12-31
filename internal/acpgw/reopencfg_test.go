package acpgw

import (
	"strings"
	"testing"
)

// A session reopened on a bridge whose model list differs (a restart, a
// move to a new build): the desk's menu becomes the new list, a pick from
// it is taken, and a desk attaching later is answered with it. The fake's
// new list has local/new in place of local/qwen (fakeForms.load).
func TestReopenConfigOptions(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"config", "config-late", "config-early"} {
		t.Run(how, func(t *testing.T) {
			g := newHomeServer(t, t.TempDir(), map[string]string{fakeLoadEnv: how})
			d := dial(t, g.hs)
			d.init()
			sid := d.newSessionIn(t.TempDir())
			before := lastConfig(d.promptAll(sid, "config"))
			if !strings.Contains(before, `"local/qwen"`) {
				t.Fatalf("the first menu: %s", before)
			}

			a := g.s.agents["fake"]
			a.mu.Lock()
			a.reload(a.sessions[sid])
			a.mu.Unlock()
			menu := lastConfig(d.promptAll(sid, "hello"))
			if !strings.Contains(menu, `"local/new"`) || strings.Contains(menu, `"local/qwen"`) {
				t.Fatalf("the desk's menu after the reopen: %q", menu)
			}

			id := d.request("session/set_config_option", map[string]any{"sessionId": sid, "configId": "model", "value": "local/new"})
			if r, _ := d.until("set answer", isResponse(id)); r.Error != nil || !strings.Contains(string(r.Result), `"currentValue":"local/new"`) {
				t.Fatalf("a pick from the new menu: %s %s", r.Result, r.Error)
			}

			d2 := dial(t, g.hs)
			d2.init()
			r, _ := d2.load(sid, "/tmp")
			if !strings.Contains(string(r.Result), `"currentValue":"local/new"`) || strings.Contains(string(r.Result), `"local/qwen"`) {
				t.Fatalf("a later desk's info: %s", r.Result)
			}
		})
	}
}

// lastConfig is the params of the last config_option_update in seen, ""
// for none.
func lastConfig(seen []got) string {
	last := ""
	for _, g := range seen {
		if g.Method == "session/update" && strings.Contains(string(g.Params), `"config_option_update"`) {
			last = string(g.Params)
		}
	}
	return last
}
