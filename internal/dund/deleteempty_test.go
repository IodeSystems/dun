package dund

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// emptyFiles writes what an engine leaves for a session dun acp started
// and nothing was asked in (measured 2026-12-11: dun acp, session/new,
// close): the fake engine writes none.
func emptyFiles(t *testing.T, ws, id string) []string {
	t.Helper()
	file := harness.SessionFile(ws, id)
	files := map[string]string{
		file:                          "",
		harness.MetaFile(ws, id):      `{"profile":"vanilla"}`,
		harness.HarnessInfoFile(file): `{}`,
		harness.TimingsPath(file):     `{"scope":"startup"}` + "\n",
		strings.TrimSuffix(file, ".jsonl") + ".plan/plan.md": "<!-- One section per step -->\n",
	}
	var names []string
	for p, body := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		names = append(names, p)
	}
	return names
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// An empty session is deleted: exactly its files go (another session's in
// the same workspace stay), the engine stops, and dund forgets it.
func TestDeleteEmpty_RemovesExactlyItsFiles(t *testing.T) {
	realAsked(t)
	svc, _, dir := newSvc(t)
	ws := t.TempDir()
	id, err := svc.Create(alice, ws, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	mine := emptyFiles(t, ws, id)
	other := emptyFiles(t, ws, id+"9")
	if err := os.MkdirAll(filepath.Join(dir, "ui", id), 0o700); err != nil {
		t.Fatal(err)
	}
	removed, err := svc.DeleteEmpty(alice, id)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(removed)
	want := []string{id + ".harness.json", id + ".jsonl", id + ".meta.json", id + ".plan", id + ".timings.jsonl"}
	if !slices.Equal(removed, want) {
		t.Fatalf("removed %v, want %v", removed, want)
	}
	for _, p := range mine {
		if exists(p) {
			t.Errorf("%s is still there", p)
		}
	}
	for _, p := range other {
		if !exists(p) {
			t.Errorf("another session's %s went too", p)
		}
	}
	if exists(filepath.Join(dir, "ui", id)) {
		t.Error("its UI state is still there")
	}
	if _, err := svc.Get(alice, id); !errors.Is(err, ErrNoSession) {
		t.Fatalf("dund still has it: %v", err)
	}
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "hi"})); err == nil {
		t.Fatal("a message reached a deleted session")
	}
}

// A session with a message in it is kept with every file: one in its
// transcript, one sent to its engine (not in the transcript yet), and
// one running a turn.
func TestDeleteEmpty_RefusesAUsedSession(t *testing.T) {
	realAsked(t)
	svc, _, _ := newSvc(t)
	check := func(name, id, ws string, files []string) {
		t.Helper()
		if _, err := svc.DeleteEmpty(alice, id); err == nil || !strings.HasPrefix(err.Error(), "kept: ") {
			t.Fatalf("%s: err %v, want kept", name, err)
		}
		for _, p := range files {
			if !exists(p) {
				t.Errorf("%s: %s went", name, p)
			}
		}
		if _, err := svc.Get(alice, id); err != nil {
			t.Errorf("%s: dund dropped it: %v", name, err)
		}
	}

	ws := t.TempDir()
	id, _ := svc.Create(alice, ws, nil, "")
	files := emptyFiles(t, ws, id)
	if err := os.WriteFile(harness.SessionFile(ws, id), []byte(`{"Kind":"user","Content":"fix it"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("transcript", id, ws, files)

	ws = t.TempDir()
	id, _ = svc.Create(alice, ws, nil, "")
	files = emptyFiles(t, ws, id)
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "hello"})); err != nil {
		t.Fatal(err)
	}
	check("sent", id, ws, files)

	ws = t.TempDir()
	id, _ = svc.Create(alice, ws, nil, "")
	files = emptyFiles(t, ws, id)
	ses, _ := svc.Get(alice, id)
	ses.actMu.Lock()
	ses.inTurn = true // a turn of the engine's own (a wake)
	ses.actMu.Unlock()
	check("turn", id, ws, files)
	ses.actMu.Lock()
	ses.inTurn = false
	ses.jobs = []proto.JobInfo{{ID: 1}}
	ses.actMu.Unlock()
	check("job", id, ws, files)
}

// A prompt from another client racing the delete: whichever takes the
// session's lock first wins, and a used session is never deleted. Either
// the message reached the engine and the session and its files are kept,
// or the delete won and the message was refused.
func TestDeleteEmpty_RacingPromptNeverDeletesAUsedSession(t *testing.T) {
	if testing.Short() {
		t.Skip("40 rounds of a race (about 6 s): not in -short")
	}
	realAsked(t)
	svc, sp, _ := newSvc(t)
	deleted, kept := 0, 0
	for i := 0; i < 40; i++ {
		ws := t.TempDir()
		id, err := svc.Create(alice, ws, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		files := emptyFiles(t, ws, id)
		start := make(chan struct{})
		var wg sync.WaitGroup
		var sendErr, delErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			sendErr = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "race " + id}))
		}()
		go func() {
			defer wg.Done()
			<-start
			// Held back a varying while, so both orders happen: the
			// delete's check is quicker than a send's way to the engine.
			for j := 0; j < (i%8)*200; j++ {
				runtime.Gosched()
			}
			_, delErr = svc.DeleteEmpty(alice, id)
		}()
		close(start)
		wg.Wait()
		switch {
		case sendErr == nil && delErr == nil:
			t.Fatalf("%s: the message was sent and the session deleted", id)
		case sendErr == nil:
			kept++
			for _, p := range files {
				if !exists(p) {
					t.Fatalf("%s: a used session lost %s", id, p)
				}
			}
			if _, err := svc.Get(alice, id); err != nil {
				t.Fatalf("%s: a used session was dropped: %v", id, err)
			}
		case delErr == nil:
			deleted++
			if slices.Contains(sp.received(), "user "+id+": race "+id) {
				t.Fatalf("%s: deleted, yet its engine took the message", id)
			}
		default:
			t.Fatalf("%s: both failed: send %v, delete %v", id, sendErr, delErr)
		}
	}
	t.Logf("deleted %d, kept %d", deleted, kept)
}
