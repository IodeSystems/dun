package acpgw

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
)

// GET and POST /nudges: the knobs of dun's config.json "nudges" the desk's
// settings set (docs/dun-acp.md "Sub-agents at once"; docs/nudges.md
// "Limits"). One today: agents.max, the row "Sub-agents at once". The
// write is harness.EditNudge, the code `dun nudges set|reset` runs: one
// writer of the file. Host-scoped and gated as every route; the desk is
// the person.
//
//	GET  → {settings: [nudgeSetting]}
//	POST {key, value} sets it; {key, reset: true} removes it from the file
//	     → {settings, message}
//
// The env var (DUN_AGENTS_MAX) is read from this gateway's environment,
// which the dun it starts inherits; set, it wins over the file, and a set
// is refused (409) with that reason. A reset is let through: it only
// clears the file. A change reaches each session, running ones within a
// second (dun reads config.json's nudges live: dunconfig live.go), and
// restarts none; a session's /limits agents N wins there.

// deskNudges are the knobs the desk may set, with the range it may set.
// agents.max has no bound in the registry (0 is read as 1); 16 here: each
// running sub-agent is a model stream and a process, a session holds twice
// agents.max, and past 16 at once one box's model or memory is the limit,
// not this. `dun nudges set` still sets a larger one.
var deskNudges = map[string]struct{ min, max int }{
	"agents.max": {1, 16},
}

// nudgeSetting is one knob as the desk shows it.
type nudgeSetting struct {
	Key     string `json:"key" doc:"<entry>.<knob>, e.g. agents.max."`
	Value   int    `json:"value" doc:"In force: running sessions read it within a second."`
	Default int    `json:"default"`
	Source  string `json:"source" doc:"default, file (set here or by dun nudges set) or env."`
	Env     string `json:"env" doc:"The env var that sets it, which wins over the file."`
	Min     int    `json:"min"`
	Max     int    `json:"max"`
}

type nudgesAnswer struct {
	Settings []nudgeSetting `json:"settings"`
	Message  string         `json:"message,omitempty"`
}

// nudgeSetRequest is POST /nudges' body.
type nudgeSetRequest struct {
	Key   string `json:"key"`
	Value int    `json:"value,omitempty"`
	Reset bool   `json:"reset,omitempty" doc:"Remove the key from config.json: the default (or the env) again."`
}

func (s *Server) serveNudges(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, nudgesNow(""))
	case http.MethodPost:
		var req nudgeSetRequest
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `the body must be JSON {"key", "value"} or {"key", "reset": true}`, http.StatusBadRequest)
			return
		}
		ans, e := setNudge(req)
		if e != nil {
			e.write(w)
			return
		}
		writeJSON(w, http.StatusOK, ans)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
	}
}

// nudgesNow is every desk knob as a session reads it now.
func nudgesNow(msg string) nudgesAnswer {
	file := dunconfig.LoadConfigFile(dunconfig.ConfigPath()).Nudges
	ans := nudgesAnswer{Settings: []nudgeSetting{}, Message: msg}
	for _, key := range []string{"agents.max"} {
		if st, ok := nudgeNow(key, file); ok {
			ans.Settings = append(ans.Settings, st)
		}
	}
	return ans
}

// nudgeNow is knob key from file and this process's env.
func nudgeNow(key string, file map[string]dunconfig.NudgeSetting) (nudgeSetting, bool) {
	b, ok := deskNudges[key]
	if !ok {
		return nudgeSetting{}, false
	}
	name, knob, _ := strings.Cut(key, ".")
	d, ok := harness.NudgeByName(name)
	if !ok {
		return nudgeSetting{}, false
	}
	for _, k := range harness.ResolveNudge(d, harness.NudgeInput{File: file}).Knobs {
		if k.Name == knob {
			return nudgeSetting{Key: key, Value: max(k.Value, b.min), Default: k.Default, Source: k.Source, Env: k.Env, Min: b.min, Max: b.max}, true
		}
	}
	return nudgeSetting{}, false
}

// setNudge is POST /nudges and the mutation setNudge.
func setNudge(req nudgeSetRequest) (nudgesAnswer, *opErr) {
	b, ok := deskNudges[req.Key]
	if !ok {
		return nudgesAnswer{}, &opErr{http.StatusBadRequest, "the desk sets agents.max only; dun nudges set sets the rest"}
	}
	if req.Reset {
		msg, err := harness.EditNudge("reset", []string{req.Key})
		if err != nil {
			return nudgesAnswer{}, &opErr{http.StatusInternalServerError, err.Error()}
		}
		return nudgesNow(msg), nil
	}
	if req.Value < b.min || req.Value > b.max {
		return nudgesAnswer{}, &opErr{http.StatusBadRequest, req.Key + ": want " + strconv.Itoa(b.min) + " to " + strconv.Itoa(b.max) + ", not " + strconv.Itoa(req.Value)}
	}
	if st, _ := nudgeNow(req.Key, dunconfig.LoadConfigFile(dunconfig.ConfigPath()).Nudges); st.Source == harness.NudgeSrcEnv {
		return nudgesAnswer{}, &opErr{http.StatusConflict, st.Env + "=" + strconv.Itoa(st.Value) + " is set in this host's environment; it wins over this setting"}
	}
	msg, err := harness.EditNudge("set", []string{req.Key, strconv.Itoa(req.Value)})
	if err != nil {
		return nudgesAnswer{}, &opErr{http.StatusInternalServerError, err.Error()}
	}
	return nudgesNow(msg), nil
}
