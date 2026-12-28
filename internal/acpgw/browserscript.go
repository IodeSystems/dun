package acpgw

// When browser_eval asks the person first (docs/dun-acp.md "Asking first";
// docs/decisions.md "Browser scripts: allow all, per window or always").
// It runs without asking on a loopback origin, on an origin allowed for
// the site in the window (bwin.scriptOK), for the session the person let
// run script on every origin in the window (bwin.scriptAll), and with the
// setting "Agents may run scripts on any site" on (scriptsAnySite: the
// person's approved system change, unless turned off since; docs/
// decisions.md "Only the person turns on scripts on any site"). Run
// unasked by the window's grant or the setting with a filled guarded
// field on the page, the window's strip says so (bwin.scriptNote).

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
)

// scriptWhy is why a script runs unasked, or scriptAsk.
type scriptWhy int

const (
	scriptAsk       scriptWhy = iota // the person is asked
	scriptLoopback                   // the page's origin is loopback
	scriptBySite                     // "Allow for this site" in this window
	scriptByWindow                   // "Allow all sites in this window", for this session
	scriptBySetting                  // the setting "Agents may run scripts on any site"
)

// scriptUnasked is the page's origin and why b's script there runs
// without asking (scriptAsk: it is asked).
func (w *bwin) scriptUnasked(b mcpBinding) (string, scriptWhy) {
	w.mu.Lock()
	origin := originOf(w.url)
	site, all := w.scriptOK[origin], w.scriptAll != "" && w.scriptAll == ownerKey(b.agent, b.sid)
	w.mu.Unlock()
	switch {
	case loopbackOrigin(origin):
		return origin, scriptLoopback
	case site:
		return origin, scriptBySite
	case all:
		return origin, scriptByWindow
	}
	if on, _ := w.h.scriptsAnySite(); on {
		return origin, scriptBySetting
	}
	return origin, scriptAsk
}

// loopbackOrigin reports whether origin (originOf's) is this machine's
// loopback: localhost, *.localhost, 127.0.0.0/8, [::1].
func loopbackOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	h := u.Hostname()
	return h != "0.0.0.0" && isLoopbackHost(h)
}

// noteScript sets the strip's line when the page holds a filled guarded
// field: a script about to run unasked can read it.
func (w *bwin) noteScript(ctx context.Context, origin string) {
	if !w.guardedFilled(ctx) {
		return
	}
	w.mu.Lock()
	w.scriptNote = "Script ran on " + origin + " with a filled password field on the page"
	w.mu.Unlock()
	w.changed()
}

// scriptsSubject is the system setting "Agents may run scripts on any
// site" of the host hostID: an OpSet change whose value is a scriptsGrant,
// signed by the person's device and approved with the passkey or the code.
func scriptsSubject(hostID string) string {
	if len(hostID) > 16 {
		hostID = hostID[:16]
	}
	return "browser.scripts." + hostID
}

// scriptsGrant is scriptsSubject's value: on, and the desk's request id,
// which names this grant (a later one has a new id).
type scriptsGrant struct {
	On      bool   `json:"on"`
	Request string `json:"request"`
	Summary string `json:"summary,omitempty"`
}

// scriptsOff is browser-scripts.json in the gateway's home: the grant
// turned off (its request id). A state file: the gateway's record.
type scriptsOff struct {
	Off string `json:"off"`
}

// errScriptsByPerson is a request to turn the setting on that is not the
// person's approved change.
var errScriptsByPerson = errors.New("the person turns this on in the desk's settings, with a passkey or the code: a request with the gateway's token alone cannot")

// scriptsAnySite is the setting now, and the grant in the log ("" none):
// on when the system's log has the person's grant and it was not turned
// off since.
func (h *browserHub) scriptsAnySite() (on bool, grant string) {
	log, host := h.s.systemLog()
	if log == nil {
		return false, ""
	}
	st := log.LogState()
	if st == nil {
		return false, ""
	}
	var g scriptsGrant
	if json.Unmarshal(st.Settings[scriptsSubject(host)], &g) != nil || g.Request == "" {
		return false, ""
	}
	return g.On && g.Request != h.offGrant(), g.Request
}

// offGrant is the grant turned off, read from browser-scripts.json once;
// later the gateway's memory is the record, so a file deleted under it
// changes nothing until a restart.
func (h *browserHub) offGrant() string {
	h.settingsMu.Lock()
	defer h.settingsMu.Unlock()
	if !h.offRead {
		h.offRead = true
		if h.s.Home != "" {
			var o scriptsOff
			if b, err := os.ReadFile(filepath.Join(h.s.Home, "browser-scripts.json")); err == nil && json.Unmarshal(b, &o) == nil {
				h.off = o.Off
			}
		}
	}
	return h.off
}

// turnOff records grant off, in memory and in browser-scripts.json.
func (h *browserHub) turnOff(grant string) error {
	h.offGrant() // read the file first, so it is not read over this
	h.settingsMu.Lock()
	defer h.settingsMu.Unlock()
	h.off = grant
	if h.s.Home == "" {
		return nil
	}
	p := filepath.Join(h.s.Home, "browser-scripts.json")
	out, _ := json.MarshalIndent(scriptsOff{grant}, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// scriptSettings is GET and PATCH /browser/settings' answer.
type scriptSettings struct {
	ScriptsAnySite bool `json:"scriptsAnySite"`
	// Subject is the system change that turns it on (scriptsSubject);
	// System: this host is in a system, so the person can.
	Subject string `json:"subject,omitempty"`
	System  bool   `json:"system"`
}

func (h *browserHub) settingsNow() scriptSettings {
	on, _ := h.scriptsAnySite()
	out := scriptSettings{ScriptsAnySite: on}
	if log, host := h.s.systemLog(); log != nil && log.LogState() != nil {
		out.Subject, out.System = scriptsSubject(host), true
	}
	return out
}

// serveSettings is /browser/settings:
//
//	GET    scriptSettings
//	PATCH  {"scriptsAnySite": false}: off, by anyone
//	PATCH  {"scriptsAnySite": true}: changes nothing; 403 unless the
//	       person's grant is on (only the approved system change turns
//	       it on)
func (h *browserHub) serveSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, h.settingsNow())
	case http.MethodPatch:
		var req struct {
			ScriptsAnySite *bool `json:"scriptsAnySite"`
		}
		b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		if json.Unmarshal(b, &req) != nil || req.ScriptsAnySite == nil {
			http.Error(w, `a JSON object: {"scriptsAnySite": true|false}`, http.StatusBadRequest)
			return
		}
		on, grant := h.scriptsAnySite()
		switch {
		case *req.ScriptsAnySite && !on:
			http.Error(w, errScriptsByPerson.Error(), http.StatusForbidden)
			return
		case !*req.ScriptsAnySite && on:
			if err := h.turnOff(grant); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		writeJSON(w, http.StatusOK, h.settingsNow())
	default:
		w.Header().Set("Allow", "GET, PATCH")
		http.Error(w, "GET or PATCH", http.StatusMethodNotAllowed)
	}
}
