package acp

import (
	"encoding/json"
	"testing"

	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// configMetas are the editor's session_info_updates that carry dund's
// config_reload, taken from what it got since the last take.
func configMetas(t *testing.T, r *rig) []configMeta {
	t.Helper()
	var out []configMeta
	for _, u := range r.ed.take() {
		if u.SessionInfoUpdate == nil {
			continue
		}
		m, ok := u.SessionInfoUpdate.Meta.Value()
		if !ok || m[configKey] == nil {
			continue
		}
		var cm configMeta
		if err := json.Unmarshal(m[configKey], &cm); err != nil {
			t.Fatal(err)
		}
		out = append(out, cm)
	}
	return out
}

// dund's config_reload reaches the editor as _meta "dun/config": waiting,
// then the restart, then a file that does not parse.
func TestConfigReload_ReachesTheEditor(t *testing.T) {
	r := newRig(t)
	r.newSession()
	var got []configMeta
	wait := func(what string) configMeta {
		t.Helper()
		got = nil
		testwait.Until(t, what, 0, func() bool { got = append(got, configMetas(t, r)...); return len(got) > 0 })
		return got[0]
	}
	r.d.emit(&proto.ConfigReload{Waiting: true})
	if m := wait("waiting"); !m.Waiting || m.Restarted {
		t.Fatalf("waiting: %+v", m)
	}
	r.d.emit(&proto.ConfigReload{Restarted: true})
	if m := wait("restarted"); !m.Restarted || m.Waiting {
		t.Fatalf("restarted: %+v", m)
	}
	r.d.emit(&proto.ConfigReload{Error: "config.json does not parse: x; sessions keep their config"})
	if m := wait("the error"); m.Error == "" {
		t.Fatalf("error: %+v", m)
	}
}
