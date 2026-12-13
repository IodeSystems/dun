package acpgw

// The person's favorite sessions (docs/dun-acp.md "The side navigation";
// Carl 2026-12-12: "something like 100 sessions, 6 active, 3 favorite"):
// the sessions they pinned to the top of the side bar, in their order.
// They are the person's, not a desk's or a browser's, so they live on the
// gateway that serves the desk, where every device of theirs reads them:
// <home>/favorites.json. GET /favorites reads the list, PUT replaces it.
// Each keeps what the side bar needs to show and resume it when no host
// lists it any more (its log gone, its host down).

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// Favorite is one pinned session.
type Favorite struct {
	Host      string `json:"host"`
	Agent     string `json:"agent"`
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd,omitempty"`
	Title     string `json:"title,omitempty"`
}

type favoritesFile struct {
	Favorites []Favorite `json:"favorites"`
}

const (
	maxFavorites    = 200       // more is not a short list
	maxFavoritesLen = 256 << 10 // the PUT's body
	maxFavoriteText = 4096      // one field
)

var favoritesMu sync.Mutex // one gateway process per home

func (s *Server) favoritesPath() string { return filepath.Join(s.Home, "favorites.json") }

// readFavorites reads the list; none when the file is missing or unreadable.
func (s *Server) readFavorites() []Favorite {
	b, err := os.ReadFile(s.favoritesPath())
	if err != nil {
		return []Favorite{}
	}
	var f favoritesFile
	if json.Unmarshal(b, &f) != nil || f.Favorites == nil {
		return []Favorite{}
	}
	return f.Favorites
}

// checkFavorites refuses a list the side bar could not use: a row without
// its host, agent or id, an oversize field, too many, or one twice.
func checkFavorites(fs []Favorite) string {
	if len(fs) > maxFavorites {
		return "at most 200 favorites"
	}
	seen := map[string]bool{}
	for _, f := range fs {
		if f.Host == "" || f.Agent == "" || f.SessionID == "" {
			return "a favorite names its host, agent and sessionId"
		}
		for _, v := range []string{f.Host, f.Agent, f.SessionID, f.Cwd, f.Title} {
			if len(v) > maxFavoriteText {
				return "a favorite's field is at most 4096 bytes"
			}
		}
		k := f.Host + "/" + f.Agent + "/" + f.SessionID
		if seen[k] {
			return "a session is a favorite once: " + k
		}
		seen[k] = true
	}
	return ""
}

func (s *Server) serveFavorites(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if s.Home == "" {
		http.Error(w, "this gateway stores no favorites", http.StatusNotFound)
		return
	}
	favoritesMu.Lock()
	defer favoritesMu.Unlock()
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, favoritesFile{Favorites: s.readFavorites()})
	case http.MethodPut:
		b, err := io.ReadAll(io.LimitReader(r.Body, maxFavoritesLen+1))
		var f favoritesFile
		if err != nil || len(b) > maxFavoritesLen || json.Unmarshal(b, &f) != nil {
			http.Error(w, `favorites are {"favorites": [{"host", "agent", "sessionId", "cwd", "title"}, ...]}`, http.StatusBadRequest)
			return
		}
		if f.Favorites == nil {
			f.Favorites = []Favorite{}
		}
		if why := checkFavorites(f.Favorites); why != "" {
			http.Error(w, why, http.StatusBadRequest)
			return
		}
		out, _ := json.Marshal(f)
		if err := os.MkdirAll(s.Home, 0o700); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		p := s.favoritesPath()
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

// dropFavorite removes session (agent, sid) of this host from the
// favorites (a delete: archive.go). A desk served by another gateway
// removes it from that one's list itself (store.deleteSession).
func (s *Server) dropFavorite(agent, sid string) {
	if s.Home == "" {
		return
	}
	favoritesMu.Lock()
	defer favoritesMu.Unlock()
	fs := s.readFavorites()
	kept := fs[:0:0]
	for _, f := range fs {
		if f.Agent == agent && f.SessionID == sid && (f.Host == s.Name || f.Host == "") {
			continue
		}
		kept = append(kept, f)
	}
	if len(kept) == len(fs) {
		return
	}
	out, _ := json.Marshal(favoritesFile{Favorites: kept})
	p := s.favoritesPath()
	if os.WriteFile(p+".tmp", out, 0o600) == nil {
		_ = os.Rename(p+".tmp", p)
	}
}
