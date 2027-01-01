package plansvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/fswatch"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

func parseForTest(text string) (*taskgraph.Graph, string, []taskgraph.Problem) {
	return planfile.ParsePreamble(text)
}

func withContentsForTest(text string, g *taskgraph.Graph) string {
	return planfile.WithContents(text, g, nil)
}

// watched is a Watcher on a fresh file store with one plan file, p, in a
// session directory under a temp root.
func watched(t *testing.T, s *Service) (*Watcher, string) {
	t.Helper()
	// The temp dir first: its removal is a cleanup too, and cleanups run
	// last first, so the watcher closes (its writes done) before it goes.
	path := filepath.Join(SessionDir(t.TempDir(), "claude", "s1"), PlanName)
	w := NewWatcher(s)
	t.Cleanup(w.Close)
	if err := w.Watch("p", path, "p"); err != nil {
		t.Fatal(err)
	}
	return w, path
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func save(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

const watchPlan = `# Plan: ship

## 1 [ ] build
done when: ` + "`true`" + ` passes

## 2 [ ] test
needs: 1
done when: ` + "`echo broken; exit 1`" + ` passes
`

// A save applies: the store has it, the block shows it; an invalid save
// applies nothing, stays as written, and the block lists its error with
// its line; the errors reach the host.
func TestWatcher_SaveAppliesOrErrors(t *testing.T) {
	s := &Service{Store: &MapStore{}, Runner: shRunner}
	w, path := watched(t, s)
	var mu sync.Mutex
	var told []Problem
	w.Errors = func(_ string, ps []Problem) { mu.Lock(); told = ps; mu.Unlock() }
	if got := read(t, path); !strings.HasPrefix(got, planfile.ContentsOpen) {
		t.Fatalf("a new plan's file: %q", got)
	}
	save(t, path, watchPlan)
	testwait.Until(t, "the save applied", 0, func() bool { return len(s.Plan("p", "").Stored().Nodes) == 2 })
	testwait.Until(t, "the block written", 0, func() bool { return strings.Contains(read(t, path), "| 2 | todo | test | 1 |") })
	if got := read(t, path); !strings.Contains(got, "ready: 1 · errors: 0") {
		t.Errorf("block: %s", got)
	}

	bad := strings.Replace(read(t, path), "needs: 1\ndone when: `echo", "needs: 9\ndone when: `echo", 1)
	save(t, path, bad)
	testwait.Until(t, "the error listed", 0, func() bool { return strings.Contains(read(t, path), "errors: 1") })
	got := read(t, path)
	if !strings.Contains(got, "needs: 9") {
		t.Errorf("the invalid text was not kept as written: %s", got)
	}
	// The error's line is the file's: the step's heading.
	lines := strings.Split(got, "\n")
	var errLine string
	for _, l := range lines {
		if strings.HasPrefix(l, "- line ") {
			errLine = l
		}
	}
	n, _ := strconv.Atoi(strings.TrimPrefix(strings.SplitN(errLine, ":", 2)[0], "- line "))
	if n < 1 || n > len(lines) || !strings.HasPrefix(lines[n-1], "## 2") && !strings.HasPrefix(lines[n-1], "needs: 9") {
		t.Errorf("error line %q does not point at step 2:\n%s", errLine, got)
	}
	if st := s.Plan("p", "").Stored().Get("2").Needs; len(st) != 1 || st[0] != "1" {
		t.Errorf("the invalid edit applied: %v", st)
	}
	// The host is told after the block is written: wait for it.
	testwait.Until(t, "the host told the error", 0, func() bool { mu.Lock(); defer mu.Unlock(); return len(told) == 1 })
}

// A box out of inotify instances: the watcher is made all the same, a
// save still applies (a look on a timer), and once a watch can be made
// the files are watched and a save applies. Before, NewWatcher
// failed and the gateway ran with no watcher: a save never applied, and
// TestNotices_CloseReachesDependents waited 1,150 s for it under load
// (i_1mb6anan95am0gw41ydswz).
func TestWatcher_NoInotifyStillApplies(t *testing.T) {
	t.Parallel()
	var can atomic.Bool
	s := &Service{Store: &MapStore{}, Runner: shRunner}
	path := filepath.Join(SessionDir(t.TempDir(), "claude", "s1"), PlanName)
	w := newWatcher(s, fswatch.Options{New: func() (*fsnotify.Watcher, error) {
		if !can.Load() {
			return nil, errors.New("too many open files")
		}
		return fsnotify.NewWatcher()
	}, Look: 20 * time.Millisecond}) // the stand-in for the watch's events: this test is of it
	t.Cleanup(w.Close)
	if w.WatchErr() == nil {
		t.Fatal("watched with no inotify")
	}
	if err := w.Watch("p", path, "p"); err != nil {
		t.Fatal(err)
	}
	save(t, path, watchPlan)
	testwait.Until(t, "the save applied with no watch", 0, func() bool { return len(s.Plan("p", "").Stored().Nodes) == 2 })

	can.Store(true)
	testwait.Until(t, "the watch made", 0, func() bool { return w.WatchErr() == nil })
	text := strings.Replace(read(t, path), "## 1 [ ] build\n", "## 1 [ ] build it\n", 1)
	save(t, path, text)
	testwait.Until(t, "the save applied with the watch", 0, func() bool { return s.Plan("p", "").Stored().Get("1").Title == "build it" })
}

// A save written in place (os.WriteFile: the file truncated, then
// written) is looked at while it is empty: nothing applies and nothing is
// written over it, so its write lands in the file and its own look applies
// it. A block written over the empty file then (a rename) would take the
// path from under the save, and the edit would be lost.
func TestWatcher_SaveInPlaceSeenEmptyIsNotLost(t *testing.T) {
	s := &Service{Store: &MapStore{}, Runner: shRunner}
	if _, err := s.Import(context.Background(), "p", "", watchPlan, false); err != nil {
		t.Fatal(err)
	}
	w, path := watched(t, s)
	bad := strings.Replace(read(t, path), "needs: 1\ndone when: `echo", "needs: 9\ndone when: `echo", 1)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w.Look("p") // the save's first half: an empty file
	if _, err := f.WriteString(bad); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the save's error listed", 0, func() bool {
		got := read(t, path)
		return strings.Contains(got, "needs: 9") && strings.Contains(got, "errors: 1")
	})
	if st := s.Plan("p", "").Stored().Get("2").Needs; len(st) != 1 || st[0] != "1" {
		t.Errorf("the invalid edit applied: %v", st)
	}
}

// Closes run their checks: a passing one closes, a failing one leaves the
// step open with the output as a note, and the rest applies.
func TestWatcher_CloseRunsChecks(t *testing.T) {
	s := &Service{Store: &MapStore{}, Runner: shRunner}
	ctx := context.Background()
	if _, err := s.Import(ctx, "p", "", watchPlan, false); err != nil {
		t.Fatal(err)
	}
	w, path := watched(t, s)
	text := read(t, path)
	text = strings.Replace(text, "## 1 [ ] build\n", "## 1 [x] build\naccount: true passed\n", 1)
	text = strings.Replace(text, "## 2 [ ] test\n", "## 2 [x] test\naccount: it passes\n", 1)
	save(t, path, text)
	_ = w
	testwait.Until(t, "step 1 closed", 0, func() bool { return s.Plan("p", "").Stored().Get("1").Status == taskgraph.Done })
	// The note is in the file as the apply's change writes it, before the
	// look writes the block with the check's error: wait for both.
	testwait.Until(t, "step 2's note and its error in the file", 0, func() bool {
		got := read(t, path)
		return strings.Contains(got, "Note from step 2 (done-when check)") && strings.Contains(got, "errors: 1")
	})
	n := s.Plan("p", "").Stored().Get("2")
	if n.Status != taskgraph.Doing && n.Status != taskgraph.Todo || !strings.Contains(n.Details, "broken") {
		t.Errorf("step 2: %s %q", n.Status, n.Details)
	}
	got := read(t, path)
	if !strings.Contains(got, "## 2 [ ] test") || !strings.Contains(got, "errors: 1") {
		t.Errorf("file: %s", got)
	}
}

// An ask written as fields is kept for the person once; the answer is
// written into the step's section and unblocks it.
func TestWatcher_AskAndAnswer(t *testing.T) {
	k := &keeper{}
	s := &Service{Store: &MapStore{}, Asks: k}
	ctx := context.Background()
	if _, err := s.Import(ctx, "p", "", "# Plan: x\n\n## 1 [ ] pick\ndone when: chosen\n", false); err != nil {
		t.Fatal(err)
	}
	w, path := watched(t, s)
	text := strings.Replace(read(t, path), "## 1 [ ] pick\n", "## 1 [!] pick\nreason: which color?\nblocked by: you\nask: which color?\noptions: red, blue\nrecommend: blue\n", 1)
	save(t, path, text)
	testwait.Until(t, "the ask kept", 0, func() bool { return len(w.Problems("p")) == 0 && k.count() == 1 })
	k.mu.Lock()
	a := k.asks[0]
	k.mu.Unlock()
	if a.Kind != AskChoose || len(a.Options) != 2 || a.Recommend != "blue" {
		t.Errorf("ask: %+v", a)
	}
	w.Look("p") // nothing new: the ask is not kept twice
	if k.count() != 1 {
		t.Errorf("asks: %d", len(k.asks))
	}
	if _, err := s.Answer(ctx, "p", "1", "blue"); err != nil {
		t.Fatal(err)
	}
	got := read(t, path)
	if !strings.Contains(got, "## 1 [ ] pick") || !strings.Contains(got, planfile.AnswerPrefix) || strings.Contains(got, "ask: which") {
		t.Errorf("answered file: %s", got)
	}
}

// An outbox item written as fields is its own ask, kept once; approved,
// the step is unblocked with its item's fields kept (the owner publishes
// A clarify written in the file is kept as its ask, once; asked of
// someone it stays blocked by them. A proposal is not made in the file:
// the edit is refused.
func TestWatcher_ClarifyAndNoFileProposal(t *testing.T) {
	k := &keeper{}
	s := &Service{Store: &MapStore{}, Asks: k}
	ctx := context.Background()
	if _, err := s.Import(ctx, "p", "", "# Plan: x\n\n## 1 [ ] reply\ndone when: sent\n\n## 2 [ ] which\ndone when: known\n", false); err != nil {
		t.Fatal(err)
	}
	w, path := watched(t, s)
	text := strings.Replace(read(t, path), "## 2 [ ] which\ndone when: known\n", "## 2 [!] which\ndone when: known\nreason: ambiguous\n"+
		"blocked by: you · ask: Which archive? · kind: clarify · readings: delete: drops rows; cold: moves rows · recommend: cold · decides: requester: only Dana knows\n", 1)
	save(t, path, text)
	testwait.Until(t, "the ask kept", 0, func() bool { return len(w.Problems("p")) == 0 && k.count() == 1 })
	k.mu.Lock()
	cl := k.asks[0]
	k.mu.Unlock()
	if cl.Kind != AskClarify || cl.Decides != "requester" || cl.DecidesWhy != "only Dana knows" || cl.Recommend != "cold" {
		t.Errorf("clarify ask: %+v", cl)
	}
	w.Look("p")
	if k.count() != 1 {
		t.Errorf("asks: %d", k.count())
	}
	if _, err := s.AnswerCtl(ctx, "p", proto.PlanAnswerCtl{Step: "2", Line: "you want Dana asked", BlockedBy: "Dana", ReadyWhen: "Dana answers the question"}); err != nil {
		t.Fatal(err)
	}
	d, _ := s.Store.Load(ctx, "p")
	if n := d.Graph.Get("2"); n.Status != taskgraph.Blocked || planfile.BlockedBy(n) != "Dana" || planfile.Ask(n) != "" || planfile.Meta(n, planfile.MetaKind) != "" {
		t.Errorf("asked of Dana: %s %+v", n.Status, n.Meta)
	}
	testwait.Until(t, "the file shows it", 0, func() bool { return strings.Contains(read(t, path), "blocked by: Dana") })
	res := s.ApplyText(ctx, "p", "", strings.Replace(read(t, path), "## 1 [ ] reply\ndone when: sent\n", "## 1 [!] reply\ndone when: sent\nreason: r\n"+
		"blocked by: you · propose: text · use: reply in #eng · why: w\n\n```text\nhi\n```\n", 1), false)
	if !strings.Contains(fmt.Sprint(res.All()), "made with the propose tool") || k.count() != 1 {
		t.Errorf("a proposal written in the file: %v (asks %d)", res.All(), k.count())
	}
}

// A delegated step gets its owner, its id in delegate, and the need on its root.
func TestWatcher_Delegate(t *testing.T) {
	s := &Service{Store: &MapStore{}}
	var made []string
	s.Delegate = func(_ context.Context, plan string, n taskgraph.Node) (string, string, error) {
		made = append(made, n.Title+"@"+planfile.DelegateAgent(&n))
		return "owner-1", "owner-1#1", nil
	}
	s.Refs = refsFunc(func(_ context.Context, _ string, next *taskgraph.Graph) error {
		for _, n := range next.Nodes {
			for _, r := range planfile.XNeeds(n) {
				planfile.SetXState(n, r, planfile.XState{State: planfile.XWaiting})
			}
		}
		return nil
	})
	_, path := watched(t, s)
	save(t, path, "# Plan: x\n\n## 1 [ ] port it\ndelegate: spawn\nagent: codex\ndone when: `true` passes\n")
	testwait.Until(t, "the owner made", 0, func() bool {
		n := s.Plan("p", "").Stored().Get("1")
		return n != nil && planfile.Delegate(n) == "owner-1"
	})
	if len(made) != 1 || made[0] != "port it@codex" {
		t.Errorf("made: %v", made)
	}
	testwait.Until(t, "the file shows the need", 0, func() bool {
		got := read(t, path)
		return strings.Contains(got, "owner-1#1") && strings.Contains(got, "delegate: owner-1")
	})
}

type refsFunc func(ctx context.Context, plan string, next *taskgraph.Graph) error

func (f refsFunc) ResolveNeeds(ctx context.Context, plan string, next *taskgraph.Graph) error {
	return f(ctx, plan, next)
}

// Paths: under the root, the agent's name and the session's id; a
// containment test resolves symlinks.
func TestSessionDir(t *testing.T) {
	root := t.TempDir()
	d := SessionDir(root, "claude", "../x")
	if filepath.Dir(d) != root || filepath.Base(d) != "claude-_x" {
		t.Errorf("dir: %s", d)
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	if !InSessionDir(d, filepath.Join(d, "plan.md")) || InSessionDir(d, filepath.Join(root, "other", "plan.md")) || InSessionDir(d, d+"/../y") {
		t.Error("containment")
	}
	link := filepath.Join(d, "out")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if InSessionDir(d, filepath.Join(link, "escape.md")) {
		t.Error("a symlink out of the dir was let through")
	}
}

// An ask step (docs/asks.md): its ask: is the owner's brief, not an ask
// the host keeps; the owner gets the question at the top of its root's body.
func TestWatcher_AskStepIsDelegatedNotKept(t *testing.T) {
	k := &keeper{}
	s := &Service{Store: &MapStore{}, Asks: k}
	var body string
	s.Delegate = func(_ context.Context, plan string, n taskgraph.Node) (string, string, error) {
		body = DelegatedBody(&n)
		return "owner-1", "owner-1#1", nil
	}
	s.Refs = refsFunc(func(_ context.Context, _ string, next *taskgraph.Graph) error {
		for _, n := range next.Nodes {
			for _, r := range planfile.XNeeds(n) {
				planfile.SetXState(n, r, planfile.XState{State: planfile.XWaiting})
			}
		}
		return nil
	})
	_, path := watched(t, s)
	save(t, path, "# Plan: x\n\n## 1 [!] Cache store\nreason: the person decides; its owner briefs them\nask: SQLite or Postgres?\n"+
		"delegate: spawn\ndone when: "+planfile.AskStepDoneWhen+"\n\nThe cache is internal/cache.\n")
	testwait.Until(t, "the owner made", 0, func() bool {
		n := s.Plan("p", "").Stored().Get("1")
		return n != nil && planfile.Delegate(n) == "owner-1"
	})
	if k.count() != 0 {
		t.Fatalf("the ask step's ask was kept: %d", k.count())
	}
	if !strings.HasPrefix(body, "The person must decide: SQLite or Postgres?") || !strings.Contains(body, "internal/cache") {
		t.Fatalf("the owner's body: %q", body)
	}
}
