package acpgw

// Binding a linked file to an artifact chat (feature CA, spec
// sp_1macrs3ec76z7ct2vembqx): a file linked from a chat in a parent
// session can be chatted with as an artifact, and the gateway records
// that chat as owned through the parent — parent session -> sub-agent
// -> artifact chat, the child session <parent>.<n> as the harness
// spawns it (internal/harness/artifactchat.go). This is the
// server-side binding only: it names the file, the parent and the
// child session, and reads the file version-guarded like /fs/file
// (GET /fs/file). There is no working-copy write-back here — a keep
// is the person's own action on a sibling subtask — so the route
// answers reads only, and a bind is a record, not a write.
//
//	POST /artifacts/chat {parent, path, message?} → the binding:
//	      {parent, session, agent, file, version, message, content}
//	      400 when parent is empty or not a root session id (a child
//	      id, with '.', '/' or '#', would make <parent>.<n> unparseable
//	      as a child id), or when path is not a readable text file.
//	GET  /artifacts/chat?session=<parent>.<n>[&version=V] → the
//	      binding with the file re-read; 409 with the disk's
//	      {version, content} when version is stale, as /fs/file's
//	      write refuses a stale version. 404 for an unknown session.
//
// Bindings persist in <home>/artifacts.json (in memory when the
// gateway has no home), so a child session still names its file and
// parent after a restart. The next child number for a parent is one
// past the highest bound so far, matching the harness's child
// numbering from 1.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// artifactBinding is one artifact chat's binding: the parent session
// that carried the link, the sub-agent session it spawned, and the
// file bound as its document at its version then.
type artifactBinding struct {
	Parent  string    `json:"parent"`
	Session string    `json:"session"` // <parent>.<Agent>
	Agent   int       `json:"agent"`
	File    string    `json:"file"`    // resolved absolute path
	Version string    `json:"version"` // the file's version at bind time
	Message string    `json:"message,omitempty"`
	At      time.Time `json:"at"`
}

// artifactStore is <home>/artifacts.json: child session id → its binding.
type artifactStore struct {
	home func() string
	mu   sync.Mutex
	m    map[string]artifactBinding // loaded on first use
}

func (a *artifactStore) file() string {
	if a.home() == "" {
		return ""
	}
	return filepath.Join(a.home(), "artifacts.json")
}

func (a *artifactStore) loadLocked() {
	if a.m != nil {
		return
	}
	a.m = map[string]artifactBinding{}
	if p := a.file(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &a.m)
		}
	}
}

func (a *artifactStore) saveLocked() error {
	p := a.file()
	if p == "" {
		return nil // in memory only (a gateway with no home)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(a.m, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// nextAgent is one past the highest agent number bound under parent.
func (a *artifactStore) nextAgentLocked(parent string) int {
	next := 1
	for _, b := range a.m {
		if b.Parent == parent && b.Agent >= next {
			next = b.Agent + 1
		}
	}
	return next
}

// serveArtifactChat serves /artifacts/chat: POST binds, GET reads.
func (s *Server) serveArtifactChat(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	switch r.Method {
	case http.MethodPost:
		s.artifactBind(w, r)
	case http.MethodGet:
		s.artifactRead(w, r)
	default:
		// No write-back: binding is a record and a read, never a write.
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
	}
}

// artifactBind binds path to a new sub-agent session under parent.
func (s *Server) artifactBind(w http.ResponseWriter, r *http.Request) {
	var b artifactBindArgs
	if json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&b) != nil {
		b.Path = ""
	}
	a, e := s.bindArtifact(b)
	if e != nil {
		e.write(w)
		return
	}
	writeJSON(w, http.StatusCreated, a)
}

// artifactBindArgs is POST /artifacts/chat's body and the mutation
// bindArtifactChat's.
type artifactBindArgs struct {
	Parent  string `json:"parent"`
	Path    string `json:"path"`
	Message string `json:"message,omitempty"`
}

// bindArtifact is POST /artifacts/chat and the mutation bindArtifactChat.
func (s *Server) bindArtifact(b artifactBindArgs) (artifactChat, *opErr) {
	if strings.TrimSpace(b.Path) == "" {
		return artifactChat{}, &opErr{http.StatusBadRequest, "{parent, path, message?}"}
	}
	parent := strings.TrimSpace(b.Parent)
	if parent == "" {
		// The same refusal as the harness's: without a parent session
		// there is nothing to own the artifact chat through.
		return artifactChat{}, &opErr{http.StatusBadRequest, "artifact chat: no parent session: chat with a linked file from a parent session"}
	}
	if strings.ContainsAny(parent, ".#/") {
		// A child session id (or an address form) is not a root: the
		// <parent>.<n> this bind would name would not parse back as
		// a child id (proto.ParseChildSession rejects a dotted, slashed
		// or '#'-carrying parent), so refuse it like a missing one.
		return artifactChat{}, &opErr{http.StatusBadRequest, "artifact chat: parent is not a root session id"}
	}
	real, err := confine(b.Path, s.personRoots())
	if err != nil {
		return artifactChat{}, fileErr(err)
	}
	content, v, err := readText(real)
	if err != nil {
		return artifactChat{}, fileErr(err)
	}
	if s.artifacts == nil {
		return artifactChat{}, &opErr{http.StatusInternalServerError, "this gateway keeps no artifact bindings"}
	}
	s.artifacts.mu.Lock()
	s.artifacts.loadLocked()
	n := s.artifacts.nextAgentLocked(parent)
	binding := artifactBinding{
		Parent:  parent,
		Session: fmt.Sprintf("%s.%d", parent, n),
		Agent:   n,
		File:    real,
		Version: v,
		Message: strings.TrimSpace(b.Message),
		At:      time.Now().UTC(),
	}
	s.artifacts.m[binding.Session] = binding
	saveErr := s.artifacts.saveLocked()
	if saveErr != nil {
		// A 500 records nothing: drop the just-inserted binding
		// before unlocking, so no later GET returns it and the next
		// bind does not advance past its number.
		delete(s.artifacts.m, binding.Session)
	}
	s.artifacts.mu.Unlock()
	if saveErr != nil {
		return artifactChat{}, &opErr{http.StatusInternalServerError, saveErr.Error()}
	}
	return bindingAnswer(binding, content, v), nil
}

// artifactRead re-reads a bound session's file, version-guarded.
func (s *Server) artifactRead(w http.ResponseWriter, r *http.Request) {
	sid := r.URL.Query().Get("session")
	if sid == "" {
		http.Error(w, "?session=<parent>.<n>", http.StatusBadRequest)
		return
	}
	if s.artifacts == nil {
		http.NotFound(w, r)
		return
	}
	s.artifacts.mu.Lock()
	s.artifacts.loadLocked()
	binding, ok := s.artifacts.m[sid]
	s.artifacts.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	real, err := confine(binding.File, s.personRoots())
	if err != nil {
		fileError(w, err)
		return
	}
	content, v, err := readText(real)
	if err != nil {
		fileError(w, err)
		return
	}
	if want := r.URL.Query().Get("version"); want != "" && want != v {
		// The file changed since the caller's version: say so with
		// the disk's, as /fs/file's write does on a stale version.
		writeJSON(w, http.StatusConflict, map[string]any{"version": v, "content": content})
		return
	}
	writeJSON(w, http.StatusOK, bindingAnswer(binding, content, v))
}

// bindingAnswer is a binding with the file's current content and
// version beside it.
func bindingAnswer(b artifactBinding, content, version string) artifactChat {
	return artifactChat{Parent: b.Parent, Session: b.Session, Agent: b.Agent, File: b.File, Version: version, Message: b.Message, Content: content}
}

// artifactChat is /artifacts/chat's answer: a binding, its file's
// content and version now.
type artifactChat struct {
	Parent  string `json:"parent"`
	Session string `json:"session"`
	Agent   int    `json:"agent"`
	File    string `json:"file"`
	Version string `json:"version"`
	Message string `json:"message"`
	Content string `json:"content"`
}
