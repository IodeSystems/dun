package acpgw

// When browser_eval asks the person first (docs/dun-acp.md "Asking first";
// docs/decisions.md "Browser scripts: allow all, per window or always").
// It runs without asking on a loopback origin, on an origin allowed for
// the site in the window (bwin.scriptOK), for the session the person let
// run script on every origin in the window (bwin.scriptAll), and with the
// setting "Agents may run scripts on any site" on (browser.json's
// scripts_any_site). Run unasked by the window's grant or the setting
// with a filled guarded field on the page, the window's strip says so
// (bwin.scriptNote).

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
	if cfg, err := w.h.config(); err == nil && cfg.ScriptsAnySite {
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

var errNoSettingsHome = errors.New("this gateway has no home directory, so it keeps no settings")

// scriptSettings is GET and PATCH /browser/settings' body.
type scriptSettings struct {
	ScriptsAnySite bool `json:"scriptsAnySite"`
}

// serveSettings is /browser/settings:
//
//	GET    {scriptsAnySite}
//	PATCH  {scriptsAnySite}: browser.json's scripts_any_site
func (h *browserHub) serveSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := h.config()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, scriptSettings{cfg.ScriptsAnySite})
	case http.MethodPatch:
		var req struct {
			ScriptsAnySite *bool `json:"scriptsAnySite"`
		}
		b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		if json.Unmarshal(b, &req) != nil || req.ScriptsAnySite == nil {
			http.Error(w, `a JSON object: {"scriptsAnySite": true|false}`, http.StatusBadRequest)
			return
		}
		if err := h.setScriptsAnySite(*req.ScriptsAnySite); err != nil {
			code := http.StatusInternalServerError
			if errors.Is(err, errNoSettingsHome) {
				code = http.StatusServiceUnavailable
			}
			http.Error(w, err.Error(), code)
			return
		}
		writeJSON(w, http.StatusOK, scriptSettings{*req.ScriptsAnySite})
	default:
		w.Header().Set("Allow", "GET, PATCH")
		http.Error(w, "GET or PATCH", http.StatusMethodNotAllowed)
	}
}

// setScriptsAnySite writes scripts_any_site to browser.json, keeping its
// other keys as they are (SetBrowserConfig's config, in memory, when set).
func (h *browserHub) setScriptsAnySite(on bool) error {
	h.settingsMu.Lock()
	defer h.settingsMu.Unlock()
	h.mu.Lock()
	if h.cfg != nil {
		h.cfg.ScriptsAnySite = on
		h.mu.Unlock()
		return nil
	}
	h.mu.Unlock()
	if h.s.Home == "" {
		return errNoSettingsHome
	}
	p := filepath.Join(h.s.Home, "browser.json")
	raw := map[string]json.RawMessage{}
	b, err := os.ReadFile(p)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(b, &raw); err != nil {
			return errors.New(p + ": " + err.Error())
		}
	}
	if on {
		raw["scripts_any_site"] = json.RawMessage("true")
	} else {
		delete(raw, "scripts_any_site")
	}
	out, _ := json.MarshalIndent(raw, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
