package plansvc

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
)

// The watched plan file (docs/sessions.md "The session directory"; Carl
// 2026-12-17: "plan read and write are also bad. It should be a watched
// file."). Watcher keeps one file per plan: the agent edits it with its
// own tools, and each save is applied (ApplyText): all of it, or, with a
// problem, none of it, the last valid plan staying in force and the file
// left as the agent wrote it. Either way the contents block at the file's
// top is written again at once: the table of steps, then the errors with
// their lines. The host's own writes are small: a change made elsewhere
// (an answer, a check's result, another plan's note, a dunctl verb)
// rewrites only the sections of the steps it changed, and the block. The
// store stays the record; the file is its view and its edit surface.
//
// fsnotify watches each file's directory (a save is often a rename over
// the file); a burst of events is looked at once.

// Watcher applies edits of plan files to a Service's plans.
type Watcher struct {
	// Svc keeps the plans (WatchService: a plan's own Service instead).
	Svc *Service
	// Errors is told plan's errors after each look (nil: none are left):
	// the host keeps them, to wake the plan's owner with them at its
	// turn's end when they remain.
	Errors func(plan string, errs []Problem)
	// Debounce coalesces a burst of writes (0: 50ms).
	Debounce time.Duration

	mu     sync.Mutex
	files  map[string]*wfile // by plan
	byPath map[string]string // a file's path: its plan
	dirs   map[string]bool
	fw     *fsnotify.Watcher
	timers map[string]*time.Timer
	hooked map[*Service]bool
	closed bool
	done   chan struct{}
	looks  sync.WaitGroup // a debounced look under way (Close waits)
}

// wfile is one watched file.
type wfile struct {
	id, path, by string
	svc          *Service

	look  sync.Mutex // one look at a time
	write sync.Mutex // one write at a time
	last  string     // the file as last written or applied
	errs  []planfile.ContentsError
	probs []Problem
}

// NewWatcher is a Watcher on svc's plans (nil: each plan's is given to
// WatchService): svc's changes made elsewhere go into the files
// (svc.Changed).
func NewWatcher(svc *Service) (*Watcher, error) {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	w := &Watcher{Svc: svc, files: map[string]*wfile{}, byPath: map[string]string{}, dirs: map[string]bool{},
		fw: fw, timers: map[string]*time.Timer{}, hooked: map[*Service]bool{}, done: make(chan struct{})}
	if svc != nil {
		w.hook(svc)
	}
	go w.loop()
	return w, nil
}

// hook tells w of svc's kept changes. w.mu is held, or w is new.
func (w *Watcher) hook(svc *Service) {
	if w.hooked[svc] {
		return
	}
	w.hooked[svc] = true
	prev := svc.Changed
	svc.Changed = func(plan string, before, after *taskgraph.Graph) {
		if prev != nil {
			prev(plan, before, after)
		}
		w.changed(plan, before, after)
	}
}

// Close stops watching.
func (w *Watcher) Close() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	for _, t := range w.timers {
		t.Stop()
	}
	w.mu.Unlock()
	_ = w.fw.Close()
	<-w.done
	w.looks.Wait() // a look past its timer's Stop: its writes land first
}

// Watch keeps plan's file at path, for by (its owner, not told its own
// changes): a missing file is written from the store (an existing plan
// moves there), an existing one is looked at as an edit.
func (w *Watcher) Watch(plan, path, by string) error { return w.WatchService(w.Svc, plan, path, by) }

// WatchService is Watch for a plan that svc keeps.
func (w *Watcher) WatchService(svc *Service, plan, path, by string) error {
	if svc == nil {
		return errors.New("plan watcher: no service")
	}
	path = filepath.Clean(path)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return errors.New("plan watcher: closed")
	}
	w.hook(svc)
	f := w.files[plan]
	if f != nil && f.path == path {
		w.mu.Unlock()
		return nil
	}
	if f != nil {
		delete(w.byPath, f.path)
	}
	f = &wfile{id: plan, path: path, by: by, svc: svc}
	w.files[plan] = f
	w.byPath[path] = plan
	if !w.dirs[dir] {
		if err := w.fw.Add(dir); err != nil {
			w.mu.Unlock()
			return err
		}
		w.dirs[dir] = true
	}
	w.mu.Unlock()
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return w.Render(plan)
	}
	w.Look(plan)
	return nil
}

// Unwatch stops keeping plan's file (the file stays).
func (w *Watcher) Unwatch(plan string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if f := w.files[plan]; f != nil {
		delete(w.byPath, f.path)
		delete(w.files, plan)
	}
}

// Path is plan's file ("" not watched).
func (w *Watcher) Path(plan string) string {
	if f := w.file(plan); f != nil {
		return f.path
	}
	return ""
}

// Problems is plan's errors as the contents block lists them now.
func (w *Watcher) Problems(plan string) []Problem {
	f := w.file(plan)
	if f == nil {
		return nil
	}
	f.write.Lock()
	defer f.write.Unlock()
	return slices.Clone(f.probs)
}

func (w *Watcher) file(plan string) *wfile {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.files[plan]
}

func (w *Watcher) loop() {
	defer close(w.done)
	for {
		select {
		case ev, ok := <-w.fw.Events:
			if !ok {
				return
			}
			if ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) == 0 {
				continue
			}
			w.mu.Lock()
			plan, ok := w.byPath[filepath.Clean(ev.Name)]
			if ok && !w.closed {
				d := w.Debounce
				if d <= 0 {
					d = 50 * time.Millisecond
				}
				if t := w.timers[plan]; t != nil {
					t.Reset(d)
				} else {
					w.timers[plan] = time.AfterFunc(d, func() {
						w.mu.Lock()
						delete(w.timers, plan)
						closed := w.closed
						if !closed {
							w.looks.Add(1)
						}
						w.mu.Unlock()
						if !closed {
							defer w.looks.Done()
							w.Look(plan)
						}
					})
				}
			}
			w.mu.Unlock()
		case _, ok := <-w.fw.Errors:
			if !ok {
				return
			}
		}
	}
}

// Look applies plan's file as it is now, if it changed since it was last
// written or applied; the contents block is written again. What it came
// to (zero: nothing to look at).
func (w *Watcher) Look(plan string) Applied {
	f := w.file(plan)
	if f == nil {
		return Applied{}
	}
	f.look.Lock()
	defer f.look.Unlock()
	b, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		_ = w.Render(plan) // removed: written again from the store
		return Applied{}
	}
	if err != nil {
		return Applied{}
	}
	text := string(b)
	f.write.Lock()
	same := text == f.last
	f.write.Unlock()
	if same {
		return Applied{}
	}
	res := f.svc.ApplyText(context.Background(), plan, f.by, text, false)
	probs := res.All()
	_, at, n := planfile.SplitContents(text)
	errs := ContentsErrors(probs)
	for i := range errs {
		if errs[i].Line > at && n > 0 {
			errs[i].Line -= n // the rest's lines: the block is written again
		}
	}
	f.write.Lock()
	f.errs, f.probs = errs, probs
	f.write.Unlock()
	w.block(f)
	if w.Errors != nil {
		w.Errors(plan, probs)
	}
	return res
}

// Render writes plan's file whole from the store, with its block.
func (w *Watcher) Render(plan string) error {
	f := w.file(plan)
	if f == nil {
		return nil
	}
	d, err := f.svc.Store.Load(context.Background(), plan)
	if err != nil {
		return err
	}
	f.write.Lock()
	defer f.write.Unlock()
	f.errs, f.probs = nil, nil
	rest := planfile.MarkdownWith(&d.Graph, d.Preamble)
	return w.put(f, planfile.ContentsFor(rest, &d.Graph, nil))
}

// block writes the contents block of f's file again, the rest as it is.
func (w *Watcher) block(f *wfile) {
	d, err := f.svc.Store.Load(context.Background(), f.id)
	if err != nil {
		return
	}
	f.write.Lock()
	defer f.write.Unlock()
	b, err := os.ReadFile(f.path)
	if err != nil {
		return
	}
	rest, _, _ := planfile.SplitContents(string(b))
	_ = w.put(f, planfile.ContentsFor(rest, &d.Graph, f.errs))
}

// put writes text as f's file, atomically, when it differs. f.write is
// held.
func (w *Watcher) put(f *wfile, text string) error {
	if b, err := os.ReadFile(f.path); err == nil && string(b) == text {
		f.last = text
		return nil
	}
	if err := fsutil.WriteAtomic(f.path, []byte(text), 0o600); err != nil {
		return err
	}
	f.last = text
	return nil
}

// changed is a kept change of plan made by the host or applied from the
// file: the sections of the steps it changed that the file does not show
// as they are now are written from the store, and the block again. A
// change of the goal or of the set of steps (an import over the plan)
// writes the whole file.
func (w *Watcher) changed(plan string, before, after *taskgraph.Graph) {
	f := w.file(plan)
	if f == nil {
		return
	}
	d, err := f.svc.Store.Load(context.Background(), plan)
	if err != nil {
		return
	}
	g := &d.Graph
	f.write.Lock()
	defer f.write.Unlock()
	b, err := os.ReadFile(f.path)
	whole := err != nil || before.Goal != after.Goal
	for _, n := range before.Nodes {
		if after.Get(n.ID) == nil {
			whole = true
		}
	}
	if whole {
		_ = w.put(f, planfile.ContentsFor(planfile.MarkdownWith(g, d.Preamble), g, nil))
		return
	}
	var ids []string
	for _, n := range after.Nodes {
		if before.Get(n.ID) == nil || planfile.Section(before, n.ID) != planfile.Section(after, n.ID) {
			ids = append(ids, n.ID)
		}
	}
	rest, _, _ := planfile.SplitContents(string(b))
	rest = patch(rest, g, ids)
	rest = planfile.SetRev(rest, planfile.Rev(g))
	_ = w.put(f, planfile.ContentsFor(rest, g, f.errs))
}

// patch is text with the sections of steps ids written from g where the
// text does not show them as g has them; a step text lacks goes at its
// end.
func patch(text string, g *taskgraph.Graph, ids []string) string {
	parsed, _, _ := planfile.ParsePreamble(text)
	lines := strings.Split(text, "\n")
	spans := map[string]planfile.Span{}
	for _, s := range planfile.Spans(text) {
		if _, ok := spans[s.ID]; !ok {
			spans[s.ID] = s
		}
	}
	type repl struct {
		s    planfile.Span
		with []string
	}
	var rs []repl
	var tail []string
	for _, id := range ids {
		want := planfile.Section(g, id)
		if want == "" {
			continue
		}
		if parsed.Get(id) != nil && planfile.Section(parsed, id) == want {
			continue
		}
		sec := strings.Split(strings.TrimRight(want, "\n"), "\n")
		if s, ok := spans[id]; ok {
			rs = append(rs, repl{s, sec})
		} else {
			tail = append(tail, append([]string{""}, sec...)...)
		}
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].s.Start > rs[j].s.Start })
	for _, r := range rs {
		lines = append(lines[:r.s.Start-1], append(r.with, lines[r.s.End:]...)...)
	}
	out := strings.Join(lines, "\n")
	if len(tail) > 0 {
		out = strings.TrimRight(out, "\n") + "\n" + strings.Join(tail, "\n") + "\n"
	}
	return out
}
