package planfile

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
)

// Watches and living artifacts (docs/plan-format.md "Watches and
// artifacts"; docs/sessions.md "Watches and artifacts"; Carl 2026-12-17:
// living artifacts, "a visible mermaid diagram" kept up to date, "you could
// poke an artifact, view it's definition, and edit its script", and "We
// just defined a scripted one, but a raw one is editable"). One piece: a
// command, a trigger, and its output kept.
//
//   - A watch: `watch: <command>`, run every `every:` (default 10m); when its
//     output changes, the plan's owner is woken with `on change:` and the
//     new output.
//   - An artifact: `artifact: <file>` in the session directory. With
//     `render: <command>` it is scripted: the host reruns the command on its
//     triggers (`on: plan change, every 10m, watch`; default plan change)
//     and keeps the output in the file. Without, it is raw: a plain file the
//     owner and the person both edit.
//
// On a step they are field lines; the plan's own are lines of the preamble
// (before the first step), one item a line, its fields joined with " · ":
//
//	artifact: status.md · render: ./status.sh · on: every 10m
//	watch: gh pr checks 12 · every: 5m · on change: read the checks
//
// This file is its own block of the layer, beside the other fields: its
// keys join dunFields at init.

// The fields.
const (
	MetaWatch    = "watch"
	MetaEvery    = "every"
	MetaOnChange = "on change"
	MetaArtifact = "artifact"
	MetaRender   = "render"
	MetaOn       = "on"
	// A step's deadline (deadline.go; docs/notes/watch-and-deadline.md).
	MetaDeadline   = "deadline"
	MetaWarn       = "warn"
	MetaOnDeadline = "on deadline"
	MetaFallback   = "fallback"
)

// LivingFields are the watch, deadline and artifact fields, in the order
// the file writes them.
var LivingFields = []string{MetaWatch, MetaEvery, MetaOnChange, MetaDeadline, MetaWarn, MetaOnDeadline, MetaFallback, MetaArtifact, MetaRender, MetaOn}

func init() { dunFields = append(dunFields, LivingFields...) }

// The kinds of a living item.
const (
	KindWatch    = "watch"
	KindArtifact = "artifact"
	// KindDeadline is a step's deadline: no command, an instant on the
	// host's engine (deadline.go).
	KindDeadline = "deadline"
)

// DefaultEvery is a watch's interval when it names none; MinEvery the
// shortest one may name.
const (
	DefaultEvery = 10 * time.Minute
	MinEvery     = 10 * time.Second
)

// DerivedMermaid is dun's own scripted artifact: the plan as a mermaid
// flowchart, kept in the session directory, rendered by the host from the
// plan with no command.
const DerivedMermaid = "plan.mmd"

// reservedFiles are the session directory's files an artifact may not be.
var reservedFiles = []string{"plan.md", "overview.md", "tasks.md", ".store", DerivedMermaid}

// Trigger is when a scripted artifact is rendered again.
type Trigger struct {
	Plan  bool          // the plan changed
	Every time.Duration // on a schedule (0 none)
	Watch bool          // its watch's output changed (the step's; the plan's own)
}

// String is t as `on:` writes it.
func (t Trigger) String() string {
	var w []string
	if t.Plan {
		w = append(w, "plan change")
	}
	if t.Every > 0 {
		w = append(w, "every "+ShortDuration(t.Every))
	}
	if t.Watch {
		w = append(w, "watch")
	}
	return strings.Join(w, ", ")
}

// Living is one watch or artifact of a plan.
type Living struct {
	Kind string
	// Key names it: the folder of its runs (.runs/<Key>/) and its handle in
	// the desk's routes. A step's watch is "step-<id>", the plan's own
	// "watch-<n>" (in the preamble's order); an artifact is its file.
	Key string
	// Step is the step it is on ("" the plan's own).
	Step string
	// Command is the watch's or the render's ("" a raw artifact, or dun's
	// own).
	Command string
	// Every is a watch's interval.
	Every time.Duration
	// OnChange is what a watch's owner is told to do when its output
	// changes.
	OnChange string
	// File is an artifact's file, relative to the session directory.
	File string
	// On is a scripted artifact's triggers.
	On Trigger
	// Derived: dun's own (DerivedMermaid), rendered from the plan.
	Derived bool
	// Due is a deadline's (KindDeadline).
	Due Due
}

// Scripted: an artifact whose content a command (or dun) makes; the file
// is not hand-editable. A raw artifact is.
func (l Living) Scripted() bool { return l.Kind == KindArtifact && (l.Command != "" || l.Derived) }

// Raw: an artifact with no render.
func (l Living) Raw() bool { return l.Kind == KindArtifact && l.Command == "" && !l.Derived }

// Fields are l's field lines as the plan holds them, in order.
func (l Living) Fields() []string {
	var out []string
	if l.Derived {
		return nil
	}
	if l.Kind == KindDeadline {
		return l.Due.fields()
	}
	if l.Kind == KindWatch {
		out = append(out, MetaWatch+": "+l.Command, MetaEvery+": "+ShortDuration(l.Every))
		if l.OnChange != "" {
			out = append(out, MetaOnChange+": "+l.OnChange)
		}
		return out
	}
	out = append(out, MetaArtifact+": "+l.File)
	if l.Command != "" {
		out = append(out, MetaRender+": "+l.Command, MetaOn+": "+l.On.String())
	}
	return out
}

// ShortDuration is d as a person writes it: "10m", "1h30m", "45s".
func ShortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// ParseEvery reads an interval: a Go duration ("10m", "1h", "90s"), at
// least MinEvery.
func ParseEvery(v string) (time.Duration, error) {
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(strings.ToLower(v)), "every "))
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%q is not an interval: write it as 30s, 10m or 1h", v)
	}
	if d < MinEvery {
		return 0, fmt.Errorf("%q is too often: at least %s", v, ShortDuration(MinEvery))
	}
	return d, nil
}

// ParseOn reads `on:`: a comma list of "plan change", "every <interval>"
// and "watch".
func ParseOn(v string) (Trigger, error) {
	var t Trigger
	for _, item := range List(strings.ToLower(v)) {
		switch {
		case item == "plan change" || item == "plan":
			t.Plan = true
		case item == "watch":
			t.Watch = true
		case strings.HasPrefix(item, "every"):
			d, err := ParseEvery(item)
			if err != nil {
				return Trigger{}, err
			}
			t.Every = d
		default:
			return Trigger{}, fmt.Errorf("%q: the triggers are plan change, every <interval> and watch, a comma list", item)
		}
	}
	return t, nil
}

// CheckArtifactFile is why f cannot be an artifact's file ("" it can): a
// relative path in the session directory, not one of dun's own files.
func CheckArtifactFile(f string) string {
	switch {
	case f == "":
		return "artifact: a file in the session directory (status.md, diagram.mmd)"
	case strings.HasPrefix(f, "/") || strings.HasPrefix(f, "~"):
		return fmt.Sprintf("artifact %q: a path relative to the session directory, not an absolute one", f)
	case strings.ContainsAny(f, "\\:") || strings.ContainsFunc(f, func(r rune) bool { return r < ' ' }):
		return fmt.Sprintf("artifact %q: a plain file name", f)
	}
	c := path.Clean(f)
	if c != f || c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return fmt.Sprintf("artifact %q: a path inside the session directory, written plainly", f)
	}
	for _, part := range strings.Split(c, "/") {
		if strings.HasPrefix(part, ".") {
			return fmt.Sprintf("artifact %q: no part of it may start with a dot (.runs is dun's)", f)
		}
	}
	if slices.Contains(reservedFiles, c) {
		return fmt.Sprintf("artifact %q is dun's own file: pick another name", f)
	}
	return ""
}

// rawItem is one item's fields as written, with the line of each.
type rawItem struct {
	step   string // "" the plan's own
	fields map[string]string
	lines  map[string]int
	first  int
}

func (it *rawItem) set(k, v string, line int) {
	if it.fields == nil {
		it.fields, it.lines = map[string]string{}, map[string]int{}
	}
	it.fields[k], it.lines[k] = strings.TrimSpace(v), line
	if it.first == 0 {
		it.first = line
	}
}

func (it *rawItem) line(k string) int {
	if l, ok := it.lines[k]; ok {
		return l
	}
	return it.first
}

// livingKey: k is one of the living fields, as a key is read.
func livingKey(part string) (k, v string, ok bool) {
	k, v, ok = strings.Cut(part, ":")
	if !ok {
		return "", "", false
	}
	k = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(k)), "_", " ")
	switch k {
	case "onchange", "on-change":
		k = MetaOnChange
	case "ondeadline", "on-deadline":
		k = MetaOnDeadline
	}
	return k, v, slices.Contains(LivingFields, k)
}

// preambleItem reads a preamble line that is a plan-level item
// ("artifact: …" or "watch: …" first; " · " joins its fields).
func preambleItem(l string, no int) (*rawItem, bool) {
	t := strings.TrimSpace(l)
	k, _, ok := livingKey(t)
	if !ok || (k != MetaWatch && k != MetaArtifact) {
		return nil, false
	}
	it := &rawItem{}
	for _, part := range strings.Split(t, " · ") {
		pk, pv, ok := livingKey(part)
		if !ok {
			it.set("?"+strings.TrimSpace(part), "", no)
			continue
		}
		it.set(pk, pv, no)
	}
	return it, true
}

// rawItems is text's living items: each step's fields (one item a step,
// its watch, deadline and artifact together) and the preamble's lines;
// and every step's box, by id (a fallback is checked against it).
func rawItems(text string) ([]*rawItem, map[string]string) {
	var out []*rawItem
	boxes := map[string]string{}
	steps := map[string]*rawItem{}
	section, fields, fenced, comment := false, false, false, false
	id := ""
	for i, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		no := i + 1
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") && !(section && fields) {
			fenced = !fenced
			continue
		}
		if !section && (comment || strings.HasPrefix(t, "<!--")) {
			rest := t
			if !comment {
				rest = t[4:]
			}
			comment = !strings.Contains(rest, "-->")
			continue
		}
		if !fenced && stepHead.MatchString(l) {
			section, fields = true, true
			var rest string
			id, rest, _ = strings.Cut(strings.TrimSpace(l[3:]), " ")
			if len(rest) >= 3 && rest[0] == '[' {
				boxes[id] = rest[1:2]
			}
			continue
		}
		if fenced {
			continue
		}
		if !section {
			if it, ok := preambleItem(l, no); ok {
				out = append(out, it)
			}
			continue
		}
		if t == "" {
			fields = false
		}
		if !fields {
			continue
		}
		for _, part := range strings.Split(l, " · ") {
			k, v, ok := livingKey(part)
			if !ok {
				continue
			}
			it := steps[id]
			if it == nil {
				it = &rawItem{step: id}
				steps[id] = it
				out = append(out, it)
			}
			it.set(k, v, no)
		}
	}
	return out, boxes
}

// build is the items it holds (a step's watch and artifact are two), and
// the problems of its fields.
func (it *rawItem) build(nth func(kind string) int) ([]Living, []taskgraph.Problem) {
	var out []Living
	var probs []taskgraph.Problem
	bad := func(k, msg string) {
		probs = append(probs, taskgraph.Problem{Line: it.line(k), ID: it.step, Msg: msg})
	}
	for k := range it.fields {
		if strings.HasPrefix(k, "?") {
			bad(k, fmt.Sprintf("%q: a plan's own watch or artifact line holds only its fields (%s), joined with \" · \"", strings.TrimPrefix(k, "?"), strings.Join(LivingFields, ", ")))
		}
	}
	f := it.fields
	_, hasWatch := f[MetaWatch]
	_, hasArt := f[MetaArtifact]
	if hasWatch {
		w := Living{Kind: KindWatch, Step: it.step, Command: f[MetaWatch], Every: DefaultEvery, OnChange: f[MetaOnChange]}
		if w.Command == "" {
			bad(MetaWatch, "watch: a command whose output changes when what it watches does")
		}
		if v, ok := f[MetaEvery]; ok {
			d, err := ParseEvery(v)
			if err != nil {
				bad(MetaEvery, "every "+err.Error())
			}
			w.Every = d
		}
		if it.step != "" {
			w.Key = "step-" + it.step
		} else {
			w.Key = fmt.Sprintf("watch-%d", nth(KindWatch))
		}
		out = append(out, w)
	} else {
		for _, k := range []string{MetaEvery, MetaOnChange} {
			if _, ok := f[k]; ok {
				bad(k, k+": is a watch's: add watch: <command> (an artifact's schedule is on: every 10m)")
			}
		}
	}
	if _, ok := f[MetaDeadline]; ok {
		d, ps := it.deadline()
		for _, p := range ps {
			bad(MetaDeadline, p)
		}
		out = append(out, d)
	} else {
		for _, k := range []string{MetaWarn, MetaOnDeadline, MetaFallback} {
			if _, ok := f[k]; ok {
				bad(k, k+": is a deadline's: add deadline: <when> (2026-12-30 17:00, or 4h)")
			}
		}
	}
	if hasArt {
		a := Living{Kind: KindArtifact, Step: it.step, File: f[MetaArtifact], Command: f[MetaRender]}
		if p := CheckArtifactFile(a.File); p != "" {
			bad(MetaArtifact, p)
		}
		if v, ok := f[MetaRender]; ok && strings.TrimSpace(v) == "" {
			bad(MetaRender, "render: a command whose output is the artifact (leave render out for a raw artifact, one you edit)")
		}
		if v, ok := f[MetaOn]; ok {
			t, err := ParseOn(v)
			switch {
			case err != nil:
				bad(MetaOn, "on "+err.Error())
			case a.Command == "":
				bad(MetaOn, "on: a raw artifact (no render:) has nothing to run: add render: <command>, or leave on: out")
			}
			a.On = t
		} else if a.Command != "" {
			a.On = Trigger{Plan: true}
		}
		if a.Command != "" && a.On == (Trigger{}) {
			a.On = Trigger{Plan: true}
		}
		a.Key = a.File
		out = append(out, a)
	} else {
		for _, k := range []string{MetaRender, MetaOn} {
			if _, ok := f[k]; ok {
				bad(k, k+": is an artifact's: add artifact: <file>")
			}
		}
	}
	return out, probs
}

// livingOf is text's items and their problems: two artifacts may not
// keep one file.
func livingOf(text string) ([]Living, []taskgraph.Problem) {
	var out []Living
	var probs []taskgraph.Problem
	counts := map[string]int{}
	nth := func(kind string) int { counts[kind]++; return counts[kind] }
	files := map[string]bool{}
	items, boxes := rawItems(text)
	watched := map[string]bool{} // the scopes with a watch: a step's id, "" the plan's
	for _, it := range items {
		if _, ok := it.fields[MetaWatch]; ok {
			watched[it.step] = true
		}
	}
	for _, it := range items {
		ls, ps := it.build(nth)
		probs = append(probs, ps...)
		for _, l := range ls {
			if l.Kind == KindDeadline {
				if p := checkFallback(l, boxes); p != "" {
					probs = append(probs, taskgraph.Problem{Line: it.line(MetaFallback), ID: it.step, Msg: p})
				}
			}
			if l.Kind == KindArtifact && l.On.Watch && !watched[l.Step] {
				where := "the plan's own watch: line"
				if l.Step != "" {
					where = "a watch: on step " + l.Step
				}
				probs = append(probs, taskgraph.Problem{Line: it.line(MetaOn), ID: it.step, Msg: "on: watch renders it when a watch's output changes, and there is no " + where})
			}
			if l.Kind == KindArtifact && l.File != "" {
				if files[l.File] {
					probs = append(probs, taskgraph.Problem{Line: it.line(MetaArtifact), ID: it.step, Msg: fmt.Sprintf("artifact %q is kept by another item already: one file, one artifact", l.File)})
					continue
				}
				files[l.File] = true
			}
			out = append(out, l)
		}
	}
	return out, probs
}

// livingProblems is text's watch and artifact problems, with their lines
// (ParsePreamble).
func livingProblems(text string) []taskgraph.Problem {
	_, probs := livingOf(text)
	return probs
}

// Livings is plan g's watches and artifacts (its preamble's first, then
// each step's in order), and dun's own plan.mmd last. Items that do not
// hold together are left out (a save with them is refused).
func Livings(g *taskgraph.Graph, preamble string) []Living {
	text := LivingText(g, preamble)
	ls, _ := livingOf(text)
	// A done or dropped step's watch has nothing left to watch for: it
	// stops when the step closes (Carl 2026-12-17: "until it's merged and
	// then the watch goes away"). Reopening the step starts it again.
	closed := map[string]bool{}
	if g != nil {
		for _, n := range g.Nodes {
			if n.Status == taskgraph.Done || n.Status == taskgraph.Dropped {
				closed[n.ID] = true
			}
		}
	}
	var out []Living
	for _, l := range ls {
		if l.Kind == KindWatch && l.Command == "" || l.Kind == KindArtifact && CheckArtifactFile(l.File) != "" || l.Kind == KindDeadline && (l.Step == "" || l.Due.At.IsZero() && l.Due.In <= 0 || l.Due.Do.Alternate && l.Due.Fallback == "") {
			continue
		}
		if (l.Kind == KindWatch || l.Kind == KindDeadline) && l.Step != "" && closed[l.Step] {
			continue // a deadline met early (the step closed) does nothing
		}
		out = append(out, l)
	}
	return append(out, Living{Kind: KindArtifact, Key: DerivedMermaid, File: DerivedMermaid, On: Trigger{Plan: true}, Derived: true})
}

// LivingText is a text of g's living fields only: the preamble's item
// lines, then each step's heading and fields (what livingOf reads).
func LivingText(g *taskgraph.Graph, preamble string) string {
	var b strings.Builder
	b.WriteString("# Plan:\n")
	for _, l := range strings.Split(preamble, "\n") {
		if _, ok := preambleItem(l, 0); ok {
			b.WriteString(strings.TrimSpace(l) + "\n")
		}
	}
	if g == nil {
		return b.String()
	}
	for _, n := range g.Nodes {
		var fs []string
		for _, k := range LivingFields {
			if v := meta(n, k); v != "" {
				fs = append(fs, k+": "+v)
			}
		}
		// Every step's heading, fields or not: a fallback names one.
		fmt.Fprintf(&b, "\n## %s [%s] x\n%s\n", n.ID, Box(n.Status), strings.Join(fs, "\n"))
	}
	return b.String()
}

// livingFieldOK: field is one an item of kind may be edited in.
func livingFieldOK(kind, field string) bool {
	switch kind {
	case KindWatch:
		return field == MetaWatch || field == MetaEvery || field == MetaOnChange
	case KindDeadline:
		return field == MetaDeadline || field == MetaWarn || field == MetaOnDeadline || field == MetaFallback
	}
	return field == MetaRender || field == MetaOn
}

// SetLivingField sets field of item key to value (a script edited in
// place, a trigger changed): on a step's item in g (changed in place); on
// the plan's own, in its preamble line. The preamble as it is now, and
// an error when key names no item or field is not its, or the result does
// not hold together.
func SetLivingField(g *taskgraph.Graph, preamble, key, field, value string) (string, error) {
	value = strings.Join(strings.Fields(value), " ")
	var item *Living
	for _, l := range Livings(g, preamble) {
		if l.Key == key && !l.Derived {
			l := l
			item = &l
			break
		}
	}
	if item == nil {
		return preamble, fmt.Errorf("no watch or artifact %q in the plan", key)
	}
	if !livingFieldOK(item.Kind, field) {
		return preamble, fmt.Errorf("%s: not a field of %s %q", field, item.Kind, key)
	}
	if strings.Contains(value, " · ") {
		return preamble, fmt.Errorf("%s: a value may not hold \" · \" (it joins fields on a line)", field)
	}
	if item.Step != "" {
		n := g.Get(item.Step)
		if n == nil {
			return preamble, fmt.Errorf("no step %s", item.Step)
		}
		SetMeta(n, field, value)
		if _, probs := livingOf(LivingText(g, preamble)); len(probs) > 0 {
			return preamble, Problems(probs)
		}
		return preamble, nil
	}
	// The plan's own: the n-th watch line, or the artifact's line.
	lines := strings.Split(preamble, "\n")
	watches := 0
	at := -1
	for i, l := range lines {
		it, ok := preambleItem(l, i+1)
		if !ok {
			continue
		}
		if _, w := it.fields[MetaWatch]; w {
			watches++
			if item.Kind == KindWatch && fmt.Sprintf("watch-%d", watches) == key {
				at = i
			}
		}
		if item.Kind == KindArtifact && it.fields[MetaArtifact] == item.File {
			at = i
		}
	}
	if at < 0 {
		return preamble, fmt.Errorf("no line for %q in the plan's notes", key)
	}
	parts := strings.Split(strings.TrimSpace(lines[at]), " · ")
	set := false
	for i, p := range parts {
		if k, _, ok := livingKey(p); ok && k == field {
			parts[i], set = field+": "+value, true
		}
	}
	if !set {
		parts = append(parts, field+": "+value)
	}
	if value == "" {
		parts = slices.DeleteFunc(parts, func(p string) bool { k, _, _ := livingKey(p); return k == field })
	}
	lines[at] = strings.Join(parts, " · ")
	out := strings.Join(lines, "\n")
	if _, probs := livingOf(LivingText(g, out)); len(probs) > 0 {
		return preamble, Problems(probs)
	}
	return out, nil
}

// commandWord is a command's first word.
var commandWord = regexp.MustCompile(`^\s*(\S+)`)

// ScriptFile is the file a command runs, when it is one in the plan's
// folder ("./render.sh", "scripts/status.py --json"; a path with a slash or
// a dot-slash): its path relative to the folder; "" when the command is
// written inline (a pipeline, a tool on the PATH).
func ScriptFile(command string) string {
	m := commandWord.FindStringSubmatch(command)
	if m == nil {
		return ""
	}
	w := m[1]
	switch w {
	case "bash", "sh", "python", "python3", "node", "ruby", "perl":
		rest := strings.Fields(command)
		if len(rest) < 2 || strings.HasPrefix(rest[1], "-") {
			return ""
		}
		w = rest[1]
	}
	if !strings.Contains(w, "/") || strings.HasPrefix(w, "/") || strings.HasPrefix(w, "~") || strings.ContainsAny(w, "|&;<>$`'\"(){}*?") {
		return ""
	}
	c := path.Clean(w)
	if c == ".." || strings.HasPrefix(c, "../") {
		return ""
	}
	return c
}
