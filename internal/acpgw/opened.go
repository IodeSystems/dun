package acpgw

// What the person opened from each chat (docs/product.md "The chat's
// panel": "a resource is in the panel once the person opened it from the
// chat; nothing is added for them"; docs/decisions.md "The chat's details
// drawer"). One entry per chat and resource: the chat's session key, the
// resource's key in the desk ("file:<path>", "ask:<id>",
// "job:<owner>:<id>"), its kind, its name and when it was first opened.
// Kept as the pins are (pinned.go), on the gateway that serves the desk,
// where every device of the person's reads them: <home>/opened.json. GET
// /opened reads the list, PUT replaces it; the desk trims it (at most 50
// a chat).

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// Opened is one resource the person opened from a chat.
type Opened struct {
	Chat string `json:"chat"`
	Key  string `json:"key"`
	Kind string `json:"kind,omitempty"` // file, proposal, question, job
	Name string `json:"name,omitempty"`
	Host string `json:"host,omitempty"`
	Made string `json:"made,omitempty"` // a file's: "wrote" or "refers to"
	At   string `json:"at,omitempty"`   // when it was first opened, RFC 3339
}

type openedFile struct {
	Opened []Opened `json:"opened"`
}

const (
	maxOpened     = 2000
	maxOpenedLen  = 2 << 20
	maxOpenedText = 4096
)

var openedMu sync.Mutex // one gateway process per home

func (s *Server) openedPath() string { return filepath.Join(s.Home, "opened.json") }

func (s *Server) readOpened() []Opened {
	b, err := os.ReadFile(s.openedPath())
	if err != nil {
		return []Opened{}
	}
	var f openedFile
	if json.Unmarshal(b, &f) != nil || f.Opened == nil {
		return []Opened{}
	}
	return f.Opened
}

// checkOpened refuses a list the desk could not use: an entry without its
// chat or key, an oversize field, too many, or one twice.
func checkOpened(list []Opened) string {
	if len(list) > maxOpened {
		return "at most 2000 opened resources"
	}
	seen := map[[2]string]bool{}
	for _, o := range list {
		if o.Chat == "" || o.Key == "" {
			return "an opened resource names its chat and key"
		}
		for _, v := range []string{o.Chat, o.Key, o.Kind, o.Name, o.Host, o.Made, o.At} {
			if len(v) > maxOpenedText {
				return "an opened resource's field is at most 4096 bytes"
			}
		}
		k := [2]string{o.Chat, o.Key}
		if seen[k] {
			return "a resource is listed once a chat: " + o.Chat + " " + o.Key
		}
		seen[k] = true
	}
	return ""
}

func (s *Server) serveOpened(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if s.Home == "" {
		http.Error(w, "this gateway stores no opened resources", http.StatusNotFound)
		return
	}
	openedMu.Lock()
	defer openedMu.Unlock()
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, openedFile{Opened: s.readOpened()})
	case http.MethodPut:
		b, err := io.ReadAll(io.LimitReader(r.Body, maxOpenedLen+1))
		var f openedFile
		if err != nil || len(b) > maxOpenedLen || json.Unmarshal(b, &f) != nil {
			http.Error(w, `opened resources are {"opened": [{"chat", "key", "kind", "name", "host", "made", "at"}, ...]}`, http.StatusBadRequest)
			return
		}
		if f.Opened == nil {
			f.Opened = []Opened{}
		}
		if why := checkOpened(f.Opened); why != "" {
			http.Error(w, why, http.StatusBadRequest)
			return
		}
		out, _ := json.Marshal(f)
		if err := os.MkdirAll(s.Home, 0o700); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		p := s.openedPath()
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
