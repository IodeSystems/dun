package outbox

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/proto"
)

// Approval is one item the person approved: what the publishing call
// must match, and whether it has gone out (an approval publishes once).
type Approval struct {
	ID string `json:"id"`
	// Ask is the outbox ask it approved (its host's id), Session that
	// ask's plan.
	Ask     string `json:"ask"`
	Session string `json:"session,omitempty"`
	proto.OutboxItem
	// Rev is the text's revision approved (0: as the owner wrote it).
	Rev int    `json:"rev,omitempty"`
	At  string `json:"at"`
	// Used: it went out; Pending: the owner has not been told yet (the
	// answer is on its way), so no call may use it.
	Used    bool `json:"used,omitempty"`
	Pending bool `json:"pending,omitempty"`
}

type storeFile struct {
	Approvals []Approval `json:"approvals"`
	// Revisions are the person's edits of a text item, by ask id: each
	// edit one more, the last the one shown.
	Revisions map[string][]string `json:"revisions,omitempty"`
}

// Store keeps the approvals and the revisions, in a file (path "": in
// memory).
type Store struct {
	path string

	mu sync.Mutex
	f  storeFile
}

// keep is how long an approval stays once it has gone out, or was never
// used: long enough to say why a late call is refused.
const keep = 30 * 24 * time.Hour

// Open reads the store at path ("" in memory). A file that does not read
// is kept aside (.bad) and the store starts empty: an approval lost is
// asked again, never guessed.
func Open(path string) *Store {
	s := &Store{path: path}
	if path == "" {
		return s
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	if err := json.Unmarshal(b, &s.f); err != nil {
		log.Printf("outbox: %s: %v (kept as %s.bad)", path, err, path)
		_ = os.Rename(path, path+".bad")
		s.f = storeFile{}
	}
	return s
}

func (s *Store) saveLocked() {
	cut := time.Now().Add(-keep).UTC().Format(time.RFC3339)
	kept := s.f.Approvals[:0]
	for _, a := range s.f.Approvals {
		if a.At >= cut {
			kept = append(kept, a)
		}
	}
	s.f.Approvals = kept
	if s.path == "" {
		return
	}
	b, err := json.MarshalIndent(s.f, "", "  ")
	if err == nil {
		if err = os.MkdirAll(filepath.Dir(s.path), 0o700); err == nil {
			err = fsutil.WriteAtomic(s.path, append(b, '\n'), 0o600)
		}
	}
	if err != nil {
		log.Printf("outbox: %v", err)
	}
}

// Revise records the person's edit of ask's text: a new revision when it
// differs from the last shown (orig, the owner's, when none); the
// revision shown now.
func (s *Store) Revise(ask, orig, text string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	revs := s.f.Revisions[ask]
	last := orig
	if len(revs) > 0 {
		last = revs[len(revs)-1]
	}
	if Same(last, text) {
		return len(revs)
	}
	if s.f.Revisions == nil {
		s.f.Revisions = map[string][]string{}
	}
	s.f.Revisions[ask] = append(revs, text)
	s.saveLocked()
	return len(revs) + 1
}

// Shown is ask's text as the person sees it now: the last revision (rev
// > 0), else orig.
func (s *Store) Shown(ask, orig string) (text string, rev int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	revs := s.f.Revisions[ask]
	if len(revs) == 0 {
		return orig, 0
	}
	return revs[len(revs)-1], len(revs)
}

// Forget drops ask's revisions (it is gone: answered, or its step moved
// on and the owner made a new item).
func (s *Store) Forget(ask string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.f.Revisions[ask]; ok {
		delete(s.f.Revisions, ask)
		s.saveLocked()
	}
}

// Approve records the person's approval of an item, pending until Told:
// its id, which the owner is given.
func (s *Store) Approve(a Approval) Approval {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	a.ID = "ob-" + a.Ask + "-" + hex.EncodeToString(b)
	a.At = time.Now().UTC().Format(time.RFC3339)
	a.Pending = true
	s.f.Approvals = append(s.f.Approvals, a)
	s.saveLocked()
	return a
}

// Told makes approval id usable (the owner was told it), or drops it (the
// answer did not reach the owner: the ask stays open).
func (s *Store) Told(id string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, a := range s.f.Approvals {
		if a.ID != id {
			continue
		}
		if ok {
			s.f.Approvals[i].Pending = false
			delete(s.f.Revisions, a.Ask)
		} else {
			s.f.Approvals = append(s.f.Approvals[:i], s.f.Approvals[i+1:]...)
		}
		s.saveLocked()
		return
	}
}

// ErrUnknown: no approved item has that id.
var ErrUnknown = errors.New("no approved outbox item has that id")

// take reserves approval id for one call: the approval, and done, which
// marks it used when the call went out and frees it when it did not.
func (s *Store) take(id string) (Approval, func(sent bool), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, a := range s.f.Approvals {
		if a.ID != id {
			continue
		}
		switch {
		case a.Pending:
			return a, nil, errors.New("outbox item " + id + " is being delivered to its owner: try again in a moment")
		case a.Used:
			return a, nil, errors.New("outbox item " + id + " was published already (an approval publishes once): make a new outbox item for anything more")
		}
		s.f.Approvals[i].Used = true // reserved: a second call at once is refused
		return a, func(sent bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			for j := range s.f.Approvals {
				if s.f.Approvals[j].ID == id {
					s.f.Approvals[j].Used = sent
					s.saveLocked()
					return
				}
			}
		}, nil
	}
	return Approval{}, nil, ErrUnknown
}

// Get is approval id ("" ok false: none).
func (s *Store) Get(id string) (Approval, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.f.Approvals {
		if a.ID == id {
			return a, true
		}
	}
	return Approval{}, false
}

// Same: two texts are the same message: equal once line ends and the
// space around them are the same.
func Same(a, b string) bool { return norm(a) == norm(b) }

func norm(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.Join(lines, "\n")
}

// Hash is a version as a hash of text: its sha256, hex.
func Hash(text string) string {
	sum := sha256.Sum256([]byte(norm(text)))
	return hex.EncodeToString(sum[:])
}

// Record keeps an approval made elsewhere, usable at once: the gateway
// approved it (its id, and what was approved) and the owner's host was
// told, in the answer it delivered (a dun engine's plan-answer control).
// An id already kept is left as it is, so a repeated answer never makes
// a used approval usable again.
func (s *Store) Record(a Approval) {
	if strings.TrimSpace(a.ID) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.f.Approvals {
		if x.ID == a.ID {
			return
		}
	}
	if a.At == "" {
		a.At = time.Now().UTC().Format(time.RFC3339)
	}
	a.Pending, a.Used = false, false
	s.f.Approvals = append(s.f.Approvals, a)
	s.saveLocked()
}
