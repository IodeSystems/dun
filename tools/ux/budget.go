package main

// The budgets (docs/product.md "Phase 0", step 6; docs/notes/budgets.md):
// three checks a trial can assert, over what the trial's browser recorded
// (tools/uxdesk/budget.mjs: the screen, frame by frame, in budget.jsonl;
// the driver's commands with their times, in commands.jsonl) and what dun
// wrote (its transcripts, each entry with its time). All on the
// container's one clock.
//
//	ux check open-to-screen [-budget 100ms] [-click TEXT]… [-log DIR]
//	    each click that opened a screen (the address changed, or a new
//	    composer came): from the click to the frame where the composer
//	    takes input (or, a screen with none, where the address changed).
//	    -click: that click must be one (its text has TEXT).
//	ux check change-to-screen [-budget 500ms] [-log DIR]
//	    each change dun made (a turn ended, a plan imported or a step
//	    marked, a question asked, the session renamed): from its entry in
//	    the transcript to the first frame that shows it (the turn's last
//	    words; the step with its mark; the needs bar or a row under Needs
//	    you; the title or a row titled so).
//	ux check flaps [-window 3s] [-log DIR]
//	    over the run, an ask's row, a plan step, the title or the needs bar
//	    that changed and changed back within the window with nothing the
//	    person did in between, and a reorder of the Asks list with no row's
//	    state changed. Budget: none.
//
// DIR is the trial browser's (browse.mjs serve --out): /tmp/w/trial.

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const trialLogDir = "/tmp/w/trial"

// pageLine is one line of budget.jsonl: the fields that changed.
type pageLine struct {
	T      float64      `json:"t"`
	Href   *string      `json:"href"`
	Screen *string      `json:"screen"`
	Comp   *string      `json:"comp"`
	Title  *string      `json:"title"`
	Rows   *[][3]string `json:"rows"`
	Steps  *[][2]string `json:"steps"`
	Needs  *string      `json:"needs"`
	Add    []string     `json:"add"`
	Del    []string     `json:"del"`
	Click  *string      `json:"click"`
}

// pageState is the screen after some lines.
type pageState struct {
	href, screen, comp, title, needs string
	rows                             [][3]string
	steps                            [][2]string
	lines                            map[string]bool
}

func (s *pageState) apply(l pageLine) {
	if s.lines == nil {
		s.lines = map[string]bool{}
	}
	if l.Href != nil {
		s.href = *l.Href
	}
	if l.Screen != nil {
		s.screen = *l.Screen
	}
	if l.Comp != nil {
		s.comp = *l.Comp
	}
	if l.Title != nil {
		s.title = *l.Title
	}
	if l.Needs != nil {
		s.needs = *l.Needs
	}
	if l.Rows != nil {
		s.rows = *l.Rows
	}
	if l.Steps != nil {
		s.steps = *l.Steps
	}
	for _, d := range l.Del {
		delete(s.lines, d)
	}
	for _, a := range l.Add {
		s.lines[a] = true
	}
}

// compReady is the composer's element and whether it takes input.
func (s *pageState) compReady() (id string, ready bool) {
	id, r, _ := strings.Cut(s.comp, ":")
	return id, r == "1"
}

func readPage(dir string) ([]pageLine, error) {
	f, err := os.Open(filepath.Join(dir, "budget.jsonl"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []pageLine
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		var l pageLine
		if json.Unmarshal(sc.Bytes(), &l) == nil && l.T > 0 {
			out = append(out, l)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out, sc.Err()
}

// budgetCommand is a line of commands.jsonl with its times (epoch ms).
type budgetCommand struct {
	N   int     `json:"n"`
	Cmd string  `json:"cmd"`
	Arg string  `json:"arg"`
	OK  bool    `json:"ok"`
	T0  float64 `json:"t0"`
	T1  float64 `json:"t1"`
}

func readCommands(dir string) ([]budgetCommand, error) {
	f, err := os.Open(filepath.Join(dir, "commands.jsonl"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []budgetCommand
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var c budgetCommand
		if json.Unmarshal(sc.Bytes(), &c) == nil && c.T0 > 0 {
			out = append(out, c)
		}
	}
	return out, sc.Err()
}

func ms(v float64) string { return fmt.Sprintf("%.0f ms", v) }

// ---- open-to-screen

type openTime struct {
	what   string // the click's text
	ms     float64
	how    string // "composer" or "screen"
	opened bool
}

// opens measures each click: from the page's click (else the command's
// start) to the frame its screen was ready in.
func opens(page []pageLine, cmds []budgetCommand) []openTime {
	var out []openTime
	for i, c := range cmds {
		if c.Cmd != "click" || !c.OK {
			continue
		}
		end := c.T1 + 30000
		if i+1 < len(cmds) {
			end = cmds[i+1].T0
		}
		tc := c.T0
		for _, l := range page {
			if l.Click != nil && l.T >= c.T0 && l.T <= c.T1 {
				tc = l.T
				break
			}
		}
		var st pageState
		j := 0
		for ; j < len(page) && page[j].T < tc; j++ {
			st.apply(page[j])
		}
		at0 := st.href + "\n" + st.screen
		comp0, _ := st.compReady()
		o := openTime{what: strings.Trim(c.Arg, `"`)}
		routeAt := -1.0
		for ; j < len(page) && page[j].T <= end; j++ {
			st.apply(page[j])
			if routeAt < 0 && st.href+"\n"+st.screen != at0 {
				routeAt = page[j].T
			}
			id, ready := st.compReady()
			if ready && (routeAt >= 0 || (id != "" && id != comp0)) {
				o.ms, o.how, o.opened = page[j].T-tc, "composer", true
				break
			}
		}
		if !o.opened && routeAt >= 0 {
			o.ms, o.how, o.opened = routeAt-tc, "screen", true
		}
		out = append(out, o)
	}
	return out
}

func checkOpens(dir string, budget time.Duration, must []string) (string, error) {
	page, err := readPage(dir)
	if err != nil {
		return "", err
	}
	cmds, err := readCommands(dir)
	if err != nil {
		return "", err
	}
	limit := float64(budget.Milliseconds())
	var judged, over, missing []string
	worst := 0.0
	for _, o := range opens(page, cmds) {
		if !o.opened {
			for _, m := range must {
				if strings.Contains(strings.ToLower(o.what), strings.ToLower(m)) {
					missing = append(missing, fmt.Sprintf("%q opened nothing", o.what))
				}
			}
			continue
		}
		s := fmt.Sprintf("%q %s (%s)", o.what, ms(o.ms), o.how)
		judged = append(judged, s)
		if o.ms > worst {
			worst = o.ms
		}
		if o.ms > limit {
			over = append(over, s)
		}
	}
	line := fmt.Sprintf("%d opens, worst %s (budget %s): %s", len(judged), ms(worst), ms(limit), strings.Join(judged, "; "))
	switch {
	case len(missing) > 0:
		return "", fmt.Errorf("%s; %s", strings.Join(missing, "; "), line)
	case len(judged) == 0:
		return "", errors.New("no click opened a screen")
	case len(over) > 0:
		return "", fmt.Errorf("%d of %s", len(over), line)
	}
	return line, nil
}

// ---- change-to-screen

// serverChange is a change dun made, at its time in the transcript, and
// what on screen shows it.
type serverChange struct {
	what  string
	at    float64 // epoch ms
	shows func(*pageState) bool
}

type transcriptEntry struct {
	Kind      string `json:"Kind"`
	Content   any    `json:"Content"`
	ToolName  string `json:"ToolName"`
	CreatedAt int64  `json:"CreatedAt"`
}

var (
	planStepLine   = regexp.MustCompile(`(?m)^## +\d+ +\[(.)\] +(.+?)\s*$`)
	mainTranscript = regexp.MustCompile(`^\d{8}-\d{6}(-[0-9a-z]{8})?\.jsonl$`) // a host-made id, or a device-made one (proto.ValidDeviceSessionID)
	markdownJunk   = regexp.MustCompile("[*`_]+|^[#>-]+ *")
)

// markOfBox is the desk's marks (desk/src/plans/plans.ts markOf) a plan
// line's box can show as.
func markOfBox(box string) []string {
	switch box {
	case "x", "X":
		return []string{"done"}
	case " ":
		return []string{"todo", "doing"}
	case "!":
		return []string{"you", "other"}
	case "-":
		return []string{"dropped"}
	}
	return []string{"doing"}
}

func lowNorm(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// turnNeedle is what of a turn's last words the screen shows once all of
// it is there: the last 60 characters of its last line, "" too short to
// tell from anything else.
func turnNeedle(content string) string {
	var last string
	for _, l := range strings.Split(content, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			last = t
		}
	}
	last = lowNorm(markdownJunk.ReplaceAllString(last, ""))
	r := []rune(last)
	if len(r) < 24 {
		return ""
	}
	if len(r) > 60 {
		r = r[len(r)-60:]
	}
	return string(r)
}

func hasLine(st *pageState, needle string) bool {
	for l := range st.lines {
		if strings.Contains(strings.ToLower(l), needle) {
			return true
		}
	}
	return false
}

func stepShows(st *pageState, title string, marks []string) bool {
	for _, s := range st.steps {
		if lowNorm(s[0]) != lowNorm(title) {
			continue
		}
		if marks == nil {
			return true
		}
		for _, m := range marks {
			if strings.Contains(" "+s[1]+" ", " "+m+" ") {
				return true
			}
		}
	}
	return false
}

// idleAfter is how long a session says nothing after a turn for the turn
// to have left it idle.
const idleAfter = 3 * time.Second

// rowIdle: the row of the ask the person started with words is on screen
// and says it is not working.
func rowIdle(st *pageState, words string) bool {
	for _, r := range st.rows {
		t := lowNorm(r[0])
		if t == "" || t != words && !(len(t) > 10 && strings.HasPrefix(words, strings.TrimSuffix(t, "…"))) {
			continue
		}
		return !strings.Contains(" "+r[2]+" ", " working ") && !strings.Contains(" "+r[2]+" ", " planning ")
	}
	return false
}

// titleShows: the open ask's title, or a row's, is title.
func titleShows(st *pageState, title string) bool {
	if t := lowNorm(st.title); t == title || strings.HasSuffix(t, " · "+title) { // "<context> · <title>"
		return true
	}
	for _, r := range st.rows {
		if lowNorm(r[0]) == title {
			return true
		}
	}
	return false
}

func asksYou(st *pageState) bool {
	if st.needs != "" {
		return true
	}
	for _, r := range st.rows {
		if strings.Contains(strings.ToLower(r[1]), "needs you") {
			return true
		}
	}
	return false
}

// serverChanges reads each session's transcript (a main chat's or a
// discussion's; a sub-agent's is not on screen) for the changes it made.
func serverChanges(home string) ([]serverChange, int, error) {
	var out []serverChange
	short := 0
	err := filepath.WalkDir(filepath.Join(home, ".dun", "sessions"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !mainTranscript.MatchString(d.Name()) {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		var es []transcriptEntry
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<26)
		for sc.Scan() {
			var e transcriptEntry
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				es = append(es, e)
			}
		}
		text := func(e transcriptEntry) string { s, _ := e.Content.(string); return s }
		words := "" // the person's first words: the ask's row is titled by them
		for _, e := range es {
			if c := strings.TrimSpace(text(e)); e.Kind == "user" && c != "" && !strings.HasPrefix(c, "[") {
				if !strings.HasPrefix(c, "Discuss one item with the person") {
					words = lowNorm(c)
				}
				break
			}
		}
		for i, e := range es {
			at := float64(e.CreatedAt) / 1e6
			switch e.Kind {
			case "assistant":
				if strings.TrimSpace(text(e)) == "" || i+1 < len(es) && es[i+1].Kind == "tool_call" {
					continue
				}
				n := turnNeedle(text(e))
				// The session idle after it (nothing for a while, or ever):
				// its ask's row stops saying it is working.
				if words != "" && (i+1 == len(es) || es[i+1].CreatedAt-e.CreatedAt > idleAfter.Nanoseconds()) {
					said := n
					if said == "" {
						said = lowNorm(text(e))
					}
					out = append(out, serverChange{what: fmt.Sprintf("ask idle after %q", said), at: at, shows: func(st *pageState) bool { return rowIdle(st, words) }})
				}
				if n == "" {
					short++
					continue
				}
				out = append(out, serverChange{what: "turn ended (" + n + ")", at: at, shows: func(st *pageState) bool { return hasLine(st, n) }})
			case "tool_result":
				if i == 0 || es[i-1].Kind != "tool_call" {
					continue
				}
				var call struct{ Command, Path, Content, Title string }
				_ = json.Unmarshal([]byte(text(es[i-1])), &call)
				res := strings.ToLower(text(e))
				switch {
				case strings.HasSuffix(es[i-1].ToolName, "dun_rename") && call.Title != "":
					// The session renamed (its ask's title): the title or its row shows it.
					title := lowNorm(call.Title)
					out = append(out, serverChange{what: fmt.Sprintf("renamed %q", call.Title), at: at, shows: func(st *pageState) bool { return titleShows(st, title) }})
				case strings.HasPrefix(call.Command, "dunctl plan import") && strings.Contains(res, "imported"):
					var titles []string
					for _, m := range planStepLine.FindAllStringSubmatch(call.Command, -1) {
						titles = append(titles, m[2])
					}
					if len(titles) == 0 {
						continue
					}
					out = append(out, serverChange{what: fmt.Sprintf("plan of %d steps", len(titles)), at: at, shows: func(st *pageState) bool {
						for _, t := range titles {
							if !stepShows(st, t, nil) {
								return false
							}
						}
						return true
					}})
				case (call.Path == "$DUN_PLAN" || strings.HasSuffix(call.Path, "plan.md")) && strings.Contains(res, "wrote the plan"):
					for _, m := range planStepLine.FindAllStringSubmatch(call.Content, -1) {
						title, marks := m[2], markOfBox(m[1])
						out = append(out, serverChange{what: fmt.Sprintf("step %q %s", title, strings.Join(marks, "|")), at: at, shows: func(st *pageState) bool { return stepShows(st, title, marks) }})
					}
				case strings.Contains(res, "added as step") || strings.Contains(res, `"status":"pending"`):
					out = append(out, serverChange{what: "question asked", at: at, shows: asksYou})
				}
			}
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].at < out[j].at })
	return out, short, err
}

type changeTime struct {
	what  string
	ms    float64
	shown bool
}

// changeTimes is each change's time to the first frame that shows it (0
// when the screen showed it already: a reply's words streamed in before
// its entry was written).
func changeTimes(page []pageLine, changes []serverChange) []changeTime {
	var out []changeTime
	if len(page) == 0 {
		return out
	}
	for _, c := range changes {
		if c.at < page[0].T {
			continue // before the run: the fixture's history
		}
		var st pageState
		j := 0
		for ; j < len(page) && page[j].T <= c.at; j++ {
			st.apply(page[j])
		}
		ct := changeTime{what: c.what}
		if c.shows(&st) {
			ct.shown = true
		}
		for ; !ct.shown && j < len(page); j++ {
			st.apply(page[j])
			if c.shows(&st) {
				ct.ms, ct.shown = page[j].T-c.at, true
			}
		}
		out = append(out, ct)
	}
	return out
}

func checkChanges(home, dir string, budget time.Duration) (string, error) {
	page, err := readPage(dir)
	if err != nil {
		return "", err
	}
	changes, short, err := serverChanges(home)
	if err != nil {
		return "", err
	}
	limit := float64(budget.Milliseconds())
	ts := changeTimes(page, changes)
	sort.SliceStable(ts, func(i, j int) bool {
		return !ts[i].shown && ts[j].shown || ts[i].shown == ts[j].shown && ts[i].ms > ts[j].ms
	})
	var all []string
	over, worst := 0, 0.0
	for _, t := range ts {
		if !t.shown {
			all = append(all, t.what+" never shown")
			over++
			continue
		}
		all = append(all, t.what+" "+ms(t.ms))
		if t.ms > worst {
			worst = t.ms
		}
		if t.ms > limit {
			over++
		}
	}
	line := fmt.Sprintf("%d changes, worst %s (budget %s; %d short turns not judged): %s", len(ts), ms(worst), ms(limit), short, strings.Join(all, "; "))
	if len(ts) == 0 {
		return "", errors.New("no change by dun during the run")
	}
	if over > 0 {
		return "", fmt.Errorf("%d over: %s", over, line)
	}
	return line, nil
}

// ---- flaps

type flap struct {
	what  string
	at    float64 // since the run's first frame, ms
	lasts float64
}

// personActs are the times the person did something: each click the page
// got, each key and typing the driver sent (its command's start).
func personActs(page []pageLine, cmds []budgetCommand) []float64 {
	var out []float64
	for _, l := range page {
		if l.Click != nil {
			out = append(out, l.T)
		}
	}
	for _, c := range cmds {
		if c.Cmd == "key" || c.Cmd == "type" {
			out = append(out, c.T0)
		}
	}
	return out
}

// personAt reports whether the person did something between a and b.
func personAt(acts []float64, a, b float64) bool {
	for _, t := range acts {
		if t >= a && t <= b {
			return true
		}
	}
	return false
}

// flaps finds the states that changed back within window with nothing
// the person did, an ask shown done that was not, and the list's
// reorders with no state changed.
func flaps(page []pageLine, cmds []budgetCommand, window time.Duration) []flap {
	var out []flap
	if len(page) == 0 {
		return out
	}
	acts := personActs(page, cmds)
	w := float64(window.Milliseconds())
	t0 := page[0].T
	type seen struct {
		state string
		at    float64
	}
	hist := map[string][]seen{} // a thing → its states, each from when
	var order []string
	note := func(k, state string, at float64) {
		h := hist[k]
		if len(h) > 0 && h[len(h)-1].state == state {
			return
		}
		if _, ok := hist[k]; !ok {
			order = append(order, k)
		}
		hist[k] = append(h, seen{state, at})
	}
	var st pageState
	var prevRows [][3]string
	rowsSeen := false
	for _, l := range page {
		st.apply(l)
		if l.Rows != nil {
			now := map[string]string{}
			for _, r := range st.rows {
				if r[0] != "" {
					now["the row "+fmt.Sprintf("%q", r[0])] = r[1] + " · " + r[2]
				}
			}
			for k := range hist {
				if strings.HasPrefix(k, "the row ") && rowsSeen {
					if _, ok := now[k]; !ok {
						note(k, "(gone)", l.T)
					}
				}
			}
			for k, s := range now {
				note(k, s, l.T)
			}
			if rowsSeen && reordered(prevRows, st.rows) && !personAt(acts, l.T-w, l.T) {
				out = append(out, flap{what: "the Asks list reordered with no state changed", at: l.T - t0})
			}
			prevRows, rowsSeen = st.rows, true
		}
		if l.Steps != nil {
			for _, s := range st.steps {
				note("the step "+fmt.Sprintf("%q", s[0]), s[1], l.T)
			}
		}
		if l.Title != nil {
			note("the title", st.title, l.T)
		}
		if l.Needs != nil {
			note("the needs bar", map[bool]string{true: "shown", false: "(none)"}[st.needs != ""], l.T)
		}
	}
	for _, k := range order {
		h := hist[k]
		for i := 1; i < len(h); i++ {
			brief := h[i].at-h[i-1].at < w && !personAt(acts, h[i-1].at, h[i].at)
			// Back to a state it left within the window, through one other
			// or several (the title: words → folder → plan goal → words).
			back := -1
			for j := i - 2; j >= 0 && h[i].at-h[j+1].at < w && !personAt(acts, h[j+1].at, h[i].at); j-- {
				if h[j].state == h[i].state {
					back = j
					break
				}
			}
			switch {
			case back >= 0 && back == i-2:
				out = append(out, flap{what: fmt.Sprintf("%s: %s → %s → back", k, h[i-2].state, h[i-1].state), at: h[i-1].at - t0, lasts: h[i].at - h[i-1].at})
			case back >= 0:
				out = append(out, flap{what: fmt.Sprintf("%s: %s → %s → … → back", k, h[back].state, h[back+1].state), at: h[back+1].at - t0, lasts: h[i].at - h[back+1].at})
			case !brief:
			case strings.HasPrefix(k, "the row ") && strings.HasPrefix(h[i-1].state, "Done ·") && h[i].state != "(gone)":
				// done, then not: it was never done
				out = append(out, flap{what: fmt.Sprintf("%s: shown %s, then %s", k, h[i-1].state, h[i].state), at: h[i-1].at - t0, lasts: h[i].at - h[i-1].at})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].at < out[j].at })
	return out
}

// reordered: the same rows in the same states, in another order.
func reordered(a, b [][3]string) bool {
	if len(a) != len(b) {
		return false
	}
	same := true
	count := map[[3]string]int{}
	for i := range a {
		if a[i] != b[i] {
			same = false
		}
		count[a[i]]++
		count[b[i]]--
	}
	if same {
		return false
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return true
}

func checkFlaps(dir string, window time.Duration) (string, error) {
	page, err := readPage(dir)
	if err != nil {
		return "", err
	}
	cmds, err := readCommands(dir)
	if err != nil {
		return "", err
	}
	if len(page) == 0 {
		return "", errors.New("the page recorded nothing")
	}
	fl := flaps(page, cmds, window)
	span := (page[len(page)-1].T - page[0].T) / 1000
	if len(fl) == 0 {
		return fmt.Sprintf("no flaps over %.0f s (%d frames; window %s)", span, len(page), window), nil
	}
	var s []string
	for _, f := range fl {
		x := fmt.Sprintf("%s at +%.1f s", f.what, f.at/1000)
		if f.lasts > 0 {
			x += fmt.Sprintf(" (%s)", ms(f.lasts))
		}
		s = append(s, x)
	}
	return "", fmt.Errorf("%d flaps over %.0f s (window %s): %s", len(fl), span, window, strings.Join(s, "; "))
}

// runBudgetCheck is ux check open-to-screen|change-to-screen|flaps.
func runBudgetCheck(kind string, args []string, home string) (string, error) {
	fs := flag.NewFlagSet(kind, flag.ContinueOnError)
	dir := fs.String("log", trialLogDir, "the trial browser's directory (budget.jsonl, commands.jsonl)")
	switch kind {
	case "open-to-screen":
		budget := fs.Duration("budget", 100*time.Millisecond, "the most an open may take")
		var must multiFlag
		fs.Var(&must, "click", "a click (its text has this) that must open a screen; repeatable")
		if err := fs.Parse(args); err != nil {
			return "", err
		}
		return checkOpens(*dir, *budget, must)
	case "change-to-screen":
		budget := fs.Duration("budget", 500*time.Millisecond, "the most a change may take to show")
		if err := fs.Parse(args); err != nil {
			return "", err
		}
		return checkChanges(home, *dir, *budget)
	case "flaps":
		window := fs.Duration("window", 3*time.Second, "a state changed back within this is a flap")
		if err := fs.Parse(args); err != nil {
			return "", err
		}
		return checkFlaps(*dir, *window)
	}
	return "", fmt.Errorf("no budget check %q", kind)
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }
