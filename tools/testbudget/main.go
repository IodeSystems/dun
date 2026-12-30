// Command testbudget reads `go test -json` output and keeps the suite fast
// (Carl, 2026-12-22: slow development "should be seen as a sickness to be
// cured"). tools/gotest.sh runs it; docs/notes/test-times.md has the
// numbers it was set from.
//
//	testbudget text [-copy FILE] < go-test.json
//	testbudget report [-budget 20s] [-allow FILE] [-top 10] [-load-start "1.0 2.0 3.0"] FILE...
//
// -budget 0 prints the lists and checks nothing (test-changed.sh's
// summary of the smoke).
//
// text prints what go test would have printed without -json: each event's
// Output, and any line that is not JSON as it came; -copy writes the JSON
// to FILE as well. So a caller can run go test -json, keep the JSON for
// report and still show the usual log.
//
// report prints the slowest packages and the slowest top-level tests of
// the files (several go test runs, as gotest.sh's shards are), and fails
// (exit 1) when a top-level test that passed or failed took longer than
// the budget and is not on the allowlist. The allowlist is one test a
// line, "pkg Test  # why": the import path, the top-level test's name and
// a reason, which is required; a line naming a test that no longer goes
// over the budget is said, so the list does not outlive its reasons. A
// cached package's tests are left out: go test replays their old times,
// and CI's smoke listed a cached 78 s test as the run's slowest
// (2026-12-29).
//
// Beside the slowest tests it prints the box's load average at the start
// of the run (-load-start, as gotest.sh read /proc/loadavg) and at the end
// (/proc/loadavg now), so an over is read against load (Carl, 2026-12-26:
// "We want fast tests and fast build/gen steps, but we need to be
// reasonable about loaded systems"): speed is measured, not a pass/fail on
// a busy box.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

// event is one line of go test -json (cmd/test2json).
type event struct {
	Action  string
	Package string
	Test    string
	Elapsed float64
	Output  string
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "text":
		fs := flag.NewFlagSet("text", flag.ExitOnError)
		keep := fs.String("copy", "", "write the JSON as read to this file too")
		_ = fs.Parse(os.Args[2:])
		if err := textCopy(os.Stdin, os.Stdout, *keep); err != nil {
			fmt.Fprintln(os.Stderr, "testbudget:", err)
			os.Exit(2)
		}
	case "report":
		fs := flag.NewFlagSet("report", flag.ExitOnError)
		budget := fs.Duration("budget", 30*time.Second, "the most one top-level test may take")
		allow := fs.String("allow", "", "allowlist file: \"pkg Test  # why\" a line")
		top := fs.Int("top", 10, "how many packages and tests to list")
		loadStart := fs.String("load-start", "", "the load average at the run's start (/proc/loadavg's first three fields)")
		_ = fs.Parse(os.Args[2:])
		var al map[string]string
		if *allow != "" {
			var err error
			if al, err = readAllow(*allow); err != nil {
				fmt.Fprintln(os.Stderr, "testbudget:", err)
				os.Exit(2)
			}
		}
		var evs []event
		for _, f := range fs.Args() {
			fh, err := os.Open(f)
			if err != nil {
				fmt.Fprintln(os.Stderr, "testbudget:", err)
				os.Exit(2)
			}
			evs = append(evs, parse(fh)...)
			fh.Close()
		}
		if !report(os.Stdout, evs, *budget, al, *top, loadLine(*loadStart, loadavg())) {
			os.Exit(1)
		}
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: testbudget text [-copy FILE] < json | testbudget report [-budget D] [-allow FILE] [-top N] FILE...")
	os.Exit(2)
}

// textCopy is text, with the input written to the file keep as it is read
// ("" keeps none). It is gotest.sh's tee: uutils tee 0.10.0 (Ubuntu's
// coreutils) aborts on a pipe whose spare it misjudges, "2nd pipe should
// have enough spare", which killed a shard's go test with SIGPIPE
// (2026-12-28).
func textCopy(r io.Reader, w io.Writer, keep string) error {
	if keep == "" {
		return text(r, w)
	}
	f, err := os.Create(keep)
	if err != nil {
		return err
	}
	bf := bufio.NewWriter(f)
	err = text(io.TeeReader(r, bf), w)
	if ferr := bf.Flush(); err == nil {
		err = ferr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// text writes what go test prints without -json, from its -json: a
// package's own lines (ok, FAIL, build errors) as they come, a test's
// output only when it fails or never ends (a timeout's panic), without the
// === RUN framing -json adds; a line that is not an event as is.
func text(r io.Reader, w io.Writer) error {
	br := bufio.NewReaderSize(r, 1<<16)
	bw := bufio.NewWriter(w)
	defer bw.Flush()
	held := map[string][]string{} // pkg+" "+test: its output so far
	var order []string            // held's keys as they started
	flushPkg := func(pkg string) {
		for _, k := range order {
			if strings.HasPrefix(k, pkg+" ") {
				if out, ok := held[k]; ok {
					writeOut(bw, out)
					delete(held, k)
				}
			}
		}
	}
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			var e event
			switch {
			case line[0] != '{' || json.Unmarshal(line, &e) != nil:
				bw.Write(line)
			case e.Test == "":
				// The package's own lines come at its end (or before its
				// tests, a build error): a test still held never ended.
				flushPkg(e.Package)
				// -json runs the test binary verbose, so a passing package
				// says PASS before its ok line; go test without -json does not.
				if e.Output != "PASS\n" {
					bw.WriteString(e.Output)
				}
			default:
				k := e.Package + " " + e.Test
				if _, ok := held[k]; !ok {
					order = append(order, k)
				}
				if e.Output != "" {
					held[k] = append(held[k], e.Output)
				} else if held[k] == nil {
					held[k] = []string{}
				}
				switch e.Action {
				case "fail":
					writeOut(bw, held[k])
					delete(held, k)
				case "pass", "skip":
					delete(held, k)
				}
			}
			bw.Flush() // a line at a time: what a slow run says shows as it comes
		}
		if errors.Is(err, io.EOF) {
			for _, k := range order {
				if out, ok := held[k]; ok {
					writeOut(bw, out)
				}
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func writeOut(w *bufio.Writer, out []string) {
	for _, o := range out {
		if strings.HasPrefix(o, "=== ") {
			continue
		}
		w.WriteString(o)
	}
}

func parse(r io.Reader) []event {
	var evs []event
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<16), 1<<26)
	for sc.Scan() {
		b := sc.Bytes()
		if len(b) == 0 || b[0] != '{' {
			continue
		}
		var e event
		if json.Unmarshal(b, &e) == nil {
			evs = append(evs, e)
		}
	}
	// A cached package's result line is "ok  \tpkg\t(cached)"; its tests'
	// pass events carry the times of the run that was cached.
	cached := map[string]bool{}
	for _, e := range evs {
		if e.Test == "" && e.Action == "output" && strings.HasSuffix(strings.TrimSpace(e.Output), "(cached)") {
			cached[e.Package] = true
		}
	}
	if len(cached) == 0 {
		return evs
	}
	kept := evs[:0]
	for _, e := range evs {
		if !cached[e.Package] || e.Test == "" {
			kept = append(kept, e)
		}
	}
	return kept
}

// readAllow reads "pkg Test  # why" lines; # starts a comment line too.
func readAllow(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	al := map[string]string{}
	for i, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		body, why, _ := strings.Cut(line, "#")
		f := strings.Fields(body)
		if len(f) != 2 || strings.TrimSpace(why) == "" {
			return nil, fmt.Errorf("%s:%d: want \"pkg Test  # why\": %q", path, i+1, line)
		}
		al[f[0]+" "+f[1]] = strings.TrimSpace(why)
	}
	return al, nil
}

type timing struct {
	pkg, test string
	secs      float64
}

// report prints the slowest packages and top-level tests and says whether
// every test kept to the budget.
// loadavgFile is where the load average is read (Linux; elsewhere none).
var loadavgFile = "/proc/loadavg"

// loadavg is the 1, 5 and 15 minute load averages now, "" when unknown.
func loadavg() string {
	b, err := os.ReadFile(loadavgFile)
	if err != nil {
		return ""
	}
	f := strings.Fields(string(b))
	if len(f) < 3 {
		return ""
	}
	return strings.Join(f[:3], " ")
}

// loadLine says the load at the start and the end, "" when neither is known.
func loadLine(start, end string) string {
	if start == "" && end == "" {
		return ""
	}
	return fmt.Sprintf("load average (1, 5, 15 min) at the start %s, at the end %s", or(start, "unknown"), or(end, "unknown"))
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func report(w io.Writer, evs []event, budget time.Duration, allow map[string]string, top int, load string) bool {
	// A sharded package ends several times: its time is its slowest shard.
	pkgs := map[string]float64{}
	var tests []timing
	for _, e := range evs {
		if e.Action != "pass" && e.Action != "fail" {
			continue
		}
		if e.Test == "" {
			pkgs[e.Package] = max(pkgs[e.Package], e.Elapsed)
			continue
		}
		if !strings.Contains(e.Test, "/") {
			tests = append(tests, timing{e.Package, e.Test, e.Elapsed})
		}
	}
	var ps []timing
	for p, s := range pkgs {
		ps = append(ps, timing{pkg: p, secs: s})
	}
	byTime := func(s []timing) {
		sort.Slice(s, func(i, j int) bool {
			if s[i].secs != s[j].secs {
				return s[i].secs > s[j].secs
			}
			return s[i].pkg+s[i].test < s[j].pkg+s[j].test
		})
	}
	byTime(ps)
	byTime(tests)

	fmt.Fprintf(w, "\ntestbudget: the %d slowest packages\n", min(top, len(ps)))
	for _, p := range ps[:min(top, len(ps))] {
		fmt.Fprintf(w, "  %7.1fs  %s\n", p.secs, p.pkg)
	}
	fmt.Fprintf(w, "testbudget: the %d slowest tests\n", min(top, len(tests)))
	if load != "" {
		fmt.Fprintf(w, "testbudget: %s: read a slow test against it\n", load)
	}
	for _, t := range tests[:min(top, len(tests))] {
		fmt.Fprintf(w, "  %7.2fs  %s %s\n", t.secs, t.pkg, t.test)
	}

	if budget <= 0 { // -budget 0: the lists only
		return true
	}
	ok := true
	over := map[string]bool{}
	for _, t := range tests {
		if t.secs <= budget.Seconds() {
			break
		}
		key := t.pkg + " " + t.test
		over[key] = true
		if why, allowed := allow[key]; allowed {
			fmt.Fprintf(w, "testbudget: %s took %.1fs, over %s, allowed: %s\n", key, t.secs, budget, why)
			continue
		}
		ok = false
		fmt.Fprintf(w, "testbudget: FAIL %s took %.1fs, over the %s budget (make it faster, or allowlist it with a reason in tools/testbudget/allow.txt)\n", key, t.secs, budget)
	}
	ran := map[string]bool{}
	for _, t := range tests {
		ran[t.pkg+" "+t.test] = true
	}
	var stale []string
	for key := range allow {
		if ran[key] && !over[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(stale)
	for _, key := range stale {
		fmt.Fprintf(w, "testbudget: %s is allowlisted but kept to the budget this run\n", key)
	}
	return ok
}
