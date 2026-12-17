package acpgw

// Named browsers ("browser profiles" until 2026-12-17): named, persistent
// browsers on this host, under <home>/browser/profiles/<name>/ (0700; the
// directory and file keep their names): profile.json (its engine and the
// agents allowed in it) and chrome/, the browser's user-data dir with its
// cookies, storage and extensions. A named browser holds live logins: it is the
// person's, private to them, and stored as the browser stores it under
// headless Linux, without the OS keyring (--password-store=basic: cookies
// are encrypted with a fixed key, which is to say readable by anyone who
// can read the directory). A window opens throwaway (its own browser
// context, gone when it closes) or in a named browser. Chrome locks a user-data
// dir, so each open named browser is a browser process of its own, started with
// its first window and closed (cleanly, so what it holds is written out)
// with its last. Design: docs/dun-acp.md "Browser engines and named browsers".

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// NamedBrowser is a named browser as profile.json and the desks have it.
type NamedBrowser struct {
	Name    string    `json:"name"`
	Engine  string    `json:"engine,omitempty"` // "" is browser.json's browser_default
	Agents  []string  `json:"agents"`           // the agents (by name) that may use it without asking
	Created time.Time `json:"created"`
	// Extensions are unpacked extension directories loaded into it each
	// time it starts (an engine with extensions only).
	Extensions []string `json:"extensions,omitempty"`
	Open       bool     `json:"open"` // its browser runs (a window shows it): it cannot be renamed
	Windows    int      `json:"windows"`
}

var browserNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,63}$`)

func validBrowserName(n string) error {
	if !browserNameRE.MatchString(n) || strings.HasSuffix(n, " ") || strings.HasSuffix(n, ".") {
		return fmt.Errorf("%q: a browser's name is letters, digits, spaces, '.', '_' and '-' (at most 64), starting with a letter or digit", n)
	}
	return nil
}

var errNoHome = errors.New("this gateway has no home directory, so it keeps no browser profiles")

func (h *browserHub) namedDir() (string, error) {
	if h.s.Home == "" {
		return "", errNoHome
	}
	return filepath.Join(h.s.Home, "browser", "profiles"), nil
}

func (h *browserHub) browserDir(name string) (string, error) {
	if err := validBrowserName(name); err != nil {
		return "", err
	}
	d, err := h.namedDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, name), nil
}

// readNamed is name's profile.json; namedMu held.
func (h *browserHub) readNamed(name string) (NamedBrowser, error) {
	d, err := h.browserDir(name)
	if err != nil {
		return NamedBrowser{}, err
	}
	b, err := os.ReadFile(filepath.Join(d, "profile.json"))
	if os.IsNotExist(err) {
		return NamedBrowser{}, fmt.Errorf("no named browser %q", name)
	}
	if err != nil {
		return NamedBrowser{}, err
	}
	var p NamedBrowser
	if err := json.Unmarshal(b, &p); err != nil {
		return NamedBrowser{}, fmt.Errorf("browser %s: %w", name, err)
	}
	p.Name = name
	if p.Agents == nil {
		p.Agents = []string{}
	}
	return p, nil
}

// writeNamed writes p's profile.json (its directory made 0700); profMu
// held.
func (h *browserHub) writeNamed(p NamedBrowser) error {
	d, err := h.browserDir(p.Name)
	if err != nil {
		return err
	}
	root, _ := h.namedDir()
	for _, x := range []string{filepath.Dir(root), root, d} {
		if err := os.MkdirAll(x, 0o700); err != nil {
			return err
		}
		_ = os.Chmod(x, 0o700)
	}
	p.Open, p.Windows = false, 0
	b, _ := json.MarshalIndent(p, "", "  ")
	tmp := filepath.Join(d, ".profile.json.tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(d, "profile.json"))
}

// named is name's named with whether it is open.
func (h *browserHub) named(name string) (NamedBrowser, error) {
	h.namedMu.Lock()
	p, err := h.readNamed(name)
	h.namedMu.Unlock()
	if err != nil {
		return p, err
	}
	h.markOpen(&p)
	return p, nil
}

func (h *browserHub) markOpen(p *NamedBrowser) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if pr := h.procs["p:"+p.Name]; pr != nil {
		p.Open = true
	}
	for _, w := range h.wins {
		if w.named == p.Name {
			p.Windows++
		}
	}
}

// namedList are this host's namedList, by name.
func (h *browserHub) namedList() ([]NamedBrowser, error) {
	root, err := h.namedDir()
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return []NamedBrowser{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []NamedBrowser{}
	h.namedMu.Lock()
	for _, e := range ents {
		if !e.IsDir() || validBrowserName(e.Name()) != nil {
			continue
		}
		if p, err := h.readNamed(e.Name()); err == nil {
			out = append(out, p)
		}
	}
	h.namedMu.Unlock()
	for i := range out {
		h.markOpen(&out[i])
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// createNamed makes a new named browser.
func (h *browserHub) createNamed(p NamedBrowser) (NamedBrowser, error) {
	if err := validBrowserName(p.Name); err != nil {
		return p, err
	}
	if p.Engine != "" {
		cfg, err := h.config()
		if err != nil {
			return p, err
		}
		if !slices.Contains(cfg.engineNames(), p.Engine) {
			return p, fmt.Errorf("no browser engine %q (%s)", p.Engine, strings.Join(cfg.engineNames(), ", "))
		}
	}
	h.namedMu.Lock()
	defer h.namedMu.Unlock()
	if _, err := h.readNamed(p.Name); err == nil {
		return p, fmt.Errorf("there is a browser %q already", p.Name)
	}
	d, err := h.browserDir(p.Name)
	if err != nil {
		return p, err
	}
	if _, err := os.Stat(d); err == nil {
		return p, fmt.Errorf("%s is there already (not a named browser): pick another name", d)
	}
	p.Created = time.Now().UTC().Truncate(time.Second)
	if p.Agents == nil {
		p.Agents = []string{}
	}
	p.Agents = cleanAgents(p.Agents)
	return p, h.writeNamed(p)
}

func cleanAgents(as []string) []string {
	out := []string{}
	for _, a := range as {
		a = strings.TrimSpace(a)
		if a != "" && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	sort.Strings(out)
	return out
}

// namedPatch is a change to a named browser: its name (renaming; not while it
// is open), its engine, or its allowed agents.
type namedPatch struct {
	Name       *string   `json:"name"`
	Engine     *string   `json:"engine"`
	Agents     *[]string `json:"agents"`
	Extensions *[]string `json:"extensions"`
}

func (h *browserHub) updateNamed(name string, ch namedPatch) (NamedBrowser, error) {
	h.namedMu.Lock()
	defer h.namedMu.Unlock()
	p, err := h.readNamed(name)
	if err != nil {
		return p, err
	}
	if ch.Agents != nil {
		p.Agents = cleanAgents(*ch.Agents)
	}
	if ch.Engine != nil {
		p.Engine = *ch.Engine
	}
	if ch.Extensions != nil {
		p.Extensions = *ch.Extensions
	}
	if ch.Name != nil && *ch.Name != name {
		to := strings.TrimSpace(*ch.Name)
		if err := validBrowserName(to); err != nil {
			return p, err
		}
		h.mu.Lock()
		open := h.procs["p:"+name] != nil
		h.mu.Unlock()
		if open {
			return p, fmt.Errorf("browser %s is open: close its windows to rename it", name)
		}
		from, _ := h.browserDir(name)
		dest, _ := h.browserDir(to)
		if _, err := os.Stat(dest); err == nil {
			return p, fmt.Errorf("there is a browser %q already", to)
		}
		if err := os.Rename(from, dest); err != nil {
			return p, err
		}
		p.Name = to
	}
	return p, h.writeNamed(p)
}

// deleteNamed closes the named browser's windows and browser, then removes it
// and everything it holds.
func (h *browserHub) deleteNamed(name string) error {
	d, err := h.browserDir(name)
	if err != nil {
		return err
	}
	h.namedMu.Lock()
	_, err = h.readNamed(name)
	h.namedMu.Unlock()
	if err != nil {
		return err
	}
	h.mu.Lock()
	var ws []*bwin
	for _, w := range h.wins {
		if w.named == name {
			ws = append(ws, w)
		}
	}
	h.mu.Unlock()
	for _, w := range ws {
		h.close(w)
	}
	h.retireNow("p:" + name)
	h.namedMu.Lock()
	defer h.namedMu.Unlock()
	return os.RemoveAll(d)
}

// namedAllows reports whether agent may use named browser without asking.
func (h *browserHub) namedAllows(profile, agent string) bool {
	p, err := h.named(profile)
	return err == nil && slices.Contains(p.Agents, agent)
}

// allowAgent adds agent to named browser's allowed agents.
func (h *browserHub) allowAgent(profile, agent string) error {
	p, err := h.named(profile)
	if err != nil {
		return err
	}
	as := append(slices.Clone(p.Agents), agent)
	_, err = h.updateNamed(profile, namedPatch{Agents: &as})
	return err
}

// serveNamed is /browser/browsers[/<name>] (/browser/profiles, deprecated):
//
//	GET    /browser/browsers          {browsers, engines, throwaway, browserDefault, browsersOK}
//	POST   /browser/browsers          {name, engine?, agents?}: a new one
//	GET    /browser/browsers/<name>   one
//	PATCH  /browser/browsers/<name>   {name?, engine?, agents?}
//	DELETE /browser/browsers/<name>   close its windows, delete it
func (h *browserHub) serveNamed(w http.ResponseWriter, r *http.Request, name string) {
	fail := func(err error) {
		code := http.StatusBadRequest
		switch {
		case errors.Is(err, errNoHome):
			code = http.StatusServiceUnavailable
		case strings.HasPrefix(err.Error(), "no named browser"):
			code = http.StatusNotFound
		}
		http.Error(w, err.Error(), code)
	}
	if name == "" {
		switch r.Method {
		case http.MethodGet:
			ps, err := h.namedList()
			if err != nil && !errors.Is(err, errNoHome) {
				fail(err)
				return
			}
			cfg, _ := h.config()
			type eng struct {
				Name  string `json:"name"`
				Found bool   `json:"found"`
			}
			engines := []eng{}
			for _, n := range cfg.engineNames() {
				_, err := cfg.resolveEngine(n)
				engines = append(engines, eng{n, err == nil})
			}
			if ps == nil {
				ps = []NamedBrowser{}
			}
			writeJSON(w, http.StatusOK, map[string]any{"browsers": ps, "engines": engines, "throwaway": cfg.throwawayEngine(),
				"browserDefault": cfg.namedEngine(), "browsersOK": err == nil && cfg.CDPURL == ""})
		case http.MethodPost:
			var p NamedBrowser
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&p); err != nil {
				http.Error(w, "a JSON object: {name, engine?, agents?}", http.StatusBadRequest)
				return
			}
			p.Name = strings.TrimSpace(p.Name)
			p, err := h.createNamed(p)
			if err != nil {
				fail(err)
				return
			}
			writeJSON(w, http.StatusOK, p)
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
		}
		return
	}
	switch r.Method {
	case http.MethodGet:
		p, err := h.named(name)
		if err != nil {
			fail(err)
			return
		}
		writeJSON(w, http.StatusOK, p)
	case http.MethodPatch:
		var ch namedPatch
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&ch); err != nil {
			http.Error(w, "a JSON object: {name?, engine?, agents?}", http.StatusBadRequest)
			return
		}
		p, err := h.updateNamed(name, ch)
		if err != nil {
			fail(err)
			return
		}
		h.markOpen(&p)
		writeJSON(w, http.StatusOK, p)
	case http.MethodDelete:
		if err := h.deleteNamed(name); err != nil {
			fail(err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, PATCH, DELETE")
		http.Error(w, "GET, PATCH or DELETE", http.StatusMethodNotAllowed)
	}
}

// loadExtensions loads a named browser's own unpacked extensions into its
// browser.
func (h *browserHub) loadExtensions(ctx context.Context, p *browserProc, prof NamedBrowser) {
	for _, dir := range prof.Extensions {
		if err := p.conn.call(ctx, "", "Extensions.loadUnpacked", map[string]any{"path": dir}, nil); err != nil {
			h.logf("dun-acp: browser %s: extension %s: %v", prof.Name, dir, err)
		}
	}
}
