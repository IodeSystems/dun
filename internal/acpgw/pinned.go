package acpgw

// The person's pinned items (docs/desk-sections.md "Every item": "a pinned
// item stays at the top of its section ... across reloads and hosts (kept
// by the gateway, per person)"). Generic: each pin is a section and an
// item key the section gives its items (Background's "job:<agent>:<sid>:
// <owner>:<id>", Waiting on you's ask ids, …), with what the section needs
// to show it while the item is not listed (title, host). Kept like the
// favorites (favorites.go), on the gateway that serves the desk, where
// every device of the person's reads them: <home>/pinned.json. GET
// /pinned reads the list, PUT replaces it; newest pin last.

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// Pin is one pinned item.
type Pin struct {
	Section string `json:"section"`
	Key     string `json:"key"`
	Host    string `json:"host,omitempty"`
	Title   string `json:"title,omitempty"`
	At      string `json:"at,omitempty"` // when it was pinned, RFC 3339
}

type pinnedFile struct {
	Pinned []Pin `json:"pinned"`
}

const (
	maxPins      = 500
	maxPinnedLen = 512 << 10
	maxPinText   = 4096
)

var pinnedMu sync.Mutex // one gateway process per home

func (s *Server) pinnedPath() string { return filepath.Join(s.Home, "pinned.json") }

func (s *Server) readPinned() []Pin {
	b, err := os.ReadFile(s.pinnedPath())
	if err != nil {
		return []Pin{}
	}
	var f pinnedFile
	if json.Unmarshal(b, &f) != nil || f.Pinned == nil {
		return []Pin{}
	}
	return f.Pinned
}

// checkPinned refuses a list a section could not use: a pin without its
// section or key, an oversize field, too many, or one twice.
func checkPinned(ps []Pin) string {
	if len(ps) > maxPins {
		return "at most 500 pins"
	}
	seen := map[[2]string]bool{}
	for _, p := range ps {
		if p.Section == "" || p.Key == "" {
			return "a pin names its section and key"
		}
		for _, v := range []string{p.Section, p.Key, p.Host, p.Title, p.At} {
			if len(v) > maxPinText {
				return "a pin's field is at most 4096 bytes"
			}
		}
		k := [2]string{p.Section, p.Key}
		if seen[k] {
			return "an item is pinned once: " + p.Section + " " + p.Key
		}
		seen[k] = true
	}
	return ""
}

func (s *Server) servePinned(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if s.Home == "" {
		http.Error(w, "this gateway stores no pins", http.StatusNotFound)
		return
	}
	pinnedMu.Lock()
	defer pinnedMu.Unlock()
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, pinnedFile{Pinned: s.readPinned()})
	case http.MethodPut:
		b, err := io.ReadAll(io.LimitReader(r.Body, maxPinnedLen+1))
		var f pinnedFile
		if err != nil || len(b) > maxPinnedLen || json.Unmarshal(b, &f) != nil {
			http.Error(w, `pins are {"pinned": [{"section", "key", "host", "title", "at"}, ...]}`, http.StatusBadRequest)
			return
		}
		if f.Pinned == nil {
			f.Pinned = []Pin{}
		}
		if why := checkPinned(f.Pinned); why != "" {
			http.Error(w, why, http.StatusBadRequest)
			return
		}
		out, _ := json.Marshal(f)
		if err := os.MkdirAll(s.Home, 0o700); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		p := s.pinnedPath()
		if err := os.WriteFile(p+".tmp", out, 0o600); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := os.Rename(p+".tmp", p); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, f)
	default:
		w.Header().Set("Allow", "GET, PUT")
		http.Error(w, "GET or PUT", http.StatusMethodNotAllowed)
	}
}
