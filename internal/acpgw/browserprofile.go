package acpgw

// Browser profiles: named, persistent browser profiles on this host, under
// <home>/browser/profiles/<name>/ (0700): profile.json (its engine and the
// agents allowed in it) and chrome/, the browser's user-data dir with its
// cookies, storage and extensions. A profile holds live logins: it is the
// person's, private to them, and stored as the browser stores it under
// headless Linux, without the OS keyring (--password-store=basic: cookies
// are encrypted with a fixed key, which is to say readable by anyone who
// can read the directory). A window opens throwaway (its own browser
// context, gone when it closes) or in a profile. Chrome locks a user-data
// dir, so each open profile is a browser process of its own, started with
// its first window and closed (cleanly, so what it holds is written out)
// with its last. Design: docs/dun-acp.md "Browser engines and profiles".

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

// Profile is a profile as profile.json and the desks have it.
type Profile struct {
	Name    string    `json:"name"`
	Engine  string    `json:"engine,omitempty"` // "" is browser.json's profile_default
	Agents  []string  `json:"agents"`           // the agents (by name) that may use it without asking
	Created time.Time `json:"created"`
	// Extensions are unpacked extension directories loaded into it each
	// time it starts (an engine with extensions only).
	Extensions []string `json:"extensions,omitempty"`
	Open       bool     `json:"open"` // its browser runs (a window shows it): it cannot be renamed
	Windows    int      `json:"windows"`
}

var profileNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,63}$`)

func validProfileName(n string) error {
	if !profileNameRE.MatchString(n) || strings.HasSuffix(n, " ") || strings.HasSuffix(n, ".") {
		return fmt.Errorf("%q: a profile's name is letters, digits, spaces, '.', '_' and '-' (at most 64), starting with a letter or digit", n)
	}
	return nil
}

var errNoHome = errors.New("this gateway has no home directory, so it keeps no browser profiles")

func (h *browserHub) profilesDir() (string, error) {
	if h.s.Home == "" {
		return "", errNoHome
	}
	return filepath.Join(h.s.Home, "browser", "profiles"), nil
}

func (h *browserHub) profileDir(name string) (string, error) {
	if err := validProfileName(name); err != nil {
		return "", err
	}
	d, err := h.profilesDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, name), nil
}

// readProfile is name's profile.json; profMu held.
func (h *browserHub) readProfile(name string) (Profile, error) {
	d, err := h.profileDir(name)
	if err != nil {
		return Profile{}, err
	}
	b, err := os.ReadFile(filepath.Join(d, "profile.json"))
	if os.IsNotExist(err) {
		return Profile{}, fmt.Errorf("no browser profile %q", name)
	}
	if err != nil {
		return Profile{}, err
	}
	var p Profile
	if err := json.Unmarshal(b, &p); err != nil {
		return Profile{}, fmt.Errorf("profile %s: %w", name, err)
	}
	p.Name = name
	if p.Agents == nil {
		p.Agents = []string{}
	}
	return p, nil
}

// writeProfile writes p's profile.json (its directory made 0700); profMu
// held.
func (h *browserHub) writeProfile(p Profile) error {
	d, err := h.profileDir(p.Name)
	if err != nil {
		return err
	}
	root, _ := h.profilesDir()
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

// profile is name's profile with whether it is open.
func (h *browserHub) profile(name string) (Profile, error) {
	h.profMu.Lock()
	p, err := h.readProfile(name)
	h.profMu.Unlock()
	if err != nil {
		return p, err
	}
	h.markOpen(&p)
	return p, nil
}

func (h *browserHub) markOpen(p *Profile) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if pr := h.procs["p:"+p.Name]; pr != nil {
		p.Open = true
	}
	for _, w := range h.wins {
		if w.profile == p.Name {
			p.Windows++
		}
	}
}

// profiles are this host's profiles, by name.
func (h *browserHub) profiles() ([]Profile, error) {
	root, err := h.profilesDir()
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return []Profile{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Profile{}
	h.profMu.Lock()
	for _, e := range ents {
		if !e.IsDir() || validProfileName(e.Name()) != nil {
			continue
		}
		if p, err := h.readProfile(e.Name()); err == nil {
			out = append(out, p)
		}
	}
	h.profMu.Unlock()
	for i := range out {
		h.markOpen(&out[i])
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// createProfile makes a new profile.
func (h *browserHub) createProfile(p Profile) (Profile, error) {
	if err := validProfileName(p.Name); err != nil {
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
	h.profMu.Lock()
	defer h.profMu.Unlock()
	if _, err := h.readProfile(p.Name); err == nil {
		return p, fmt.Errorf("there is a profile %q already", p.Name)
	}
	d, err := h.profileDir(p.Name)
	if err != nil {
		return p, err
	}
	if _, err := os.Stat(d); err == nil {
		return p, fmt.Errorf("%s is there already (not a profile): pick another name", d)
	}
	p.Created = time.Now().UTC().Truncate(time.Second)
	if p.Agents == nil {
		p.Agents = []string{}
	}
	p.Agents = cleanAgents(p.Agents)
	return p, h.writeProfile(p)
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

// profilePatch is a change to a profile: its name (renaming; not while it
// is open), its engine, or its allowed agents.
type profilePatch struct {
	Name       *string   `json:"name"`
	Engine     *string   `json:"engine"`
	Agents     *[]string `json:"agents"`
	Extensions *[]string `json:"extensions"`
}

func (h *browserHub) updateProfile(name string, ch profilePatch) (Profile, error) {
	h.profMu.Lock()
	defer h.profMu.Unlock()
	p, err := h.readProfile(name)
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
		if err := validProfileName(to); err != nil {
			return p, err
		}
		h.mu.Lock()
		open := h.procs["p:"+name] != nil
		h.mu.Unlock()
		if open {
			return p, fmt.Errorf("profile %s is open: close its windows to rename it", name)
		}
		from, _ := h.profileDir(name)
		dest, _ := h.profileDir(to)
		if _, err := os.Stat(dest); err == nil {
			return p, fmt.Errorf("there is a profile %q already", to)
		}
		if err := os.Rename(from, dest); err != nil {
			return p, err
		}
		p.Name = to
	}
	return p, h.writeProfile(p)
}

// deleteProfile closes the profile's windows and browser, then removes it
// and everything it holds.
func (h *browserHub) deleteProfile(name string) error {
	d, err := h.profileDir(name)
	if err != nil {
		return err
	}
	h.profMu.Lock()
	_, err = h.readProfile(name)
	h.profMu.Unlock()
	if err != nil {
		return err
	}
	h.mu.Lock()
	var ws []*bwin
	for _, w := range h.wins {
		if w.profile == name {
			ws = append(ws, w)
		}
	}
	h.mu.Unlock()
	for _, w := range ws {
		h.close(w)
	}
	h.retireNow("p:" + name)
	h.profMu.Lock()
	defer h.profMu.Unlock()
	return os.RemoveAll(d)
}

// profileAllows reports whether agent may use profile without asking.
func (h *browserHub) profileAllows(profile, agent string) bool {
	p, err := h.profile(profile)
	return err == nil && slices.Contains(p.Agents, agent)
}

// allowAgent adds agent to profile's allowed agents.
func (h *browserHub) allowAgent(profile, agent string) error {
	p, err := h.profile(profile)
	if err != nil {
		return err
	}
	as := append(slices.Clone(p.Agents), agent)
	_, err = h.updateProfile(profile, profilePatch{Agents: &as})
	return err
}

// serveProfiles is /browser/profiles[/<name>]:
//
//	GET    /browser/profiles          {profiles, engines, throwaway, profileDefault}
//	POST   /browser/profiles          {name, engine?, agents?}: a new one
//	GET    /browser/profiles/<name>   one
//	PATCH  /browser/profiles/<name>   {name?, engine?, agents?}
//	DELETE /browser/profiles/<name>   close its windows, delete it
func (h *browserHub) serveProfiles(w http.ResponseWriter, r *http.Request, name string) {
	fail := func(err error) {
		code := http.StatusBadRequest
		switch {
		case errors.Is(err, errNoHome):
			code = http.StatusServiceUnavailable
		case strings.HasPrefix(err.Error(), "no browser profile"):
			code = http.StatusNotFound
		}
		http.Error(w, err.Error(), code)
	}
	if name == "" {
		switch r.Method {
		case http.MethodGet:
			ps, err := h.profiles()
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
				ps = []Profile{}
			}
			writeJSON(w, http.StatusOK, map[string]any{"profiles": ps, "engines": engines, "throwaway": cfg.throwawayEngine(),
				"profileDefault": cfg.profileEngine(), "profilesOK": err == nil && cfg.CDPURL == ""})
		case http.MethodPost:
			var p Profile
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&p); err != nil {
				http.Error(w, "a JSON object: {name, engine?, agents?}", http.StatusBadRequest)
				return
			}
			p.Name = strings.TrimSpace(p.Name)
			p, err := h.createProfile(p)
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
		p, err := h.profile(name)
		if err != nil {
			fail(err)
			return
		}
		writeJSON(w, http.StatusOK, p)
	case http.MethodPatch:
		var ch profilePatch
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&ch); err != nil {
			http.Error(w, "a JSON object: {name?, engine?, agents?}", http.StatusBadRequest)
			return
		}
		p, err := h.updateProfile(name, ch)
		if err != nil {
			fail(err)
			return
		}
		h.markOpen(&p)
		writeJSON(w, http.StatusOK, p)
	case http.MethodDelete:
		if err := h.deleteProfile(name); err != nil {
			fail(err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, PATCH, DELETE")
		http.Error(w, "GET, PATCH or DELETE", http.StatusMethodNotAllowed)
	}
}

// loadExtensions loads a profile's own unpacked extensions into its
// browser.
func (h *browserHub) loadExtensions(ctx context.Context, p *browserProc, prof Profile) {
	for _, dir := range prof.Extensions {
		if err := p.conn.call(ctx, "", "Extensions.loadUnpacked", map[string]any{"path": dir}, nil); err != nil {
			h.logf("dun-acp: profile %s: extension %s: %v", prof.Name, dir, err)
		}
	}
}
