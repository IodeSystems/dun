package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

const sample = `{"Action":"output","Package":"p","Test":"TestA","Output":"=== RUN   TestA\n"}
{"Action":"output","Package":"p","Test":"TestA","Output":"    a_test.go:1: quiet\n"}
not json at all
{"Action":"output","Package":"q","Test":"TestC","Output":"=== RUN   TestC\n"}
{"Action":"output","Package":"q","Test":"TestC","Output":"    c_test.go:9: broke\n"}
{"Action":"output","Package":"q","Test":"TestC","Output":"--- FAIL: TestC (1.00s)\n"}
{"Action":"output","Package":"q","Test":"TestE","Output":"panic: test timed out\n"}
{"Action":"pass","Package":"p","Test":"TestA","Elapsed":30.5}
{"Action":"pass","Package":"p","Test":"TestA/sub","Elapsed":30}
{"Action":"pass","Package":"p","Test":"TestB","Elapsed":25}
{"Action":"fail","Package":"q","Test":"TestC","Elapsed":1}
{"Action":"pass","Package":"q","Test":"TestD","Elapsed":0}
{"Action":"output","Package":"p","Output":"PASS\n"}
{"Action":"pass","Package":"p","Elapsed":40}
{"Action":"pass","Package":"p","Elapsed":42}
{"Action":"output","Package":"q","Output":"FAIL\tq\t2.0s\n"}
{"Action":"fail","Package":"q","Elapsed":2}
`

// -copy keeps the input byte for byte beside the text (gotest.sh's tee).
func TestTextCopy(t *testing.T) {
	t.Parallel()
	keep := t.TempDir() + "/part.json"
	var out bytes.Buffer
	if err := textCopy(strings.NewReader(sample), &out, keep); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(keep)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != sample {
		t.Fatalf("the copy differs from the input: %q", b)
	}
	var plain bytes.Buffer
	if err := text(strings.NewReader(sample), &plain); err != nil {
		t.Fatal(err)
	}
	if out.String() != plain.String() {
		t.Fatalf("text with -copy = %q, without %q", out.String(), plain.String())
	}
}

func TestText(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := text(strings.NewReader(sample), &out); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "not json at all\n    c_test.go:9: broke\n--- FAIL: TestC (1.00s)\npanic: test timed out\nFAIL\tq\t2.0s\n"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
}

func TestReport(t *testing.T) {
	t.Parallel()
	evs := parse(strings.NewReader(sample))
	for _, c := range []struct {
		name   string
		allow  map[string]string
		ok     bool
		want   []string
		absent []string
	}{
		{"none allowed", nil, false, []string{
			"42.0s  p\n", // a package's time is its slowest run
			"FAIL p TestA took 30.5s",
			"FAIL p TestB took 25.0s",
		}, []string{"TestA/sub", "TestC took"}},
		{"one allowed", map[string]string{"p TestA": "slow on purpose"}, false, []string{
			"p TestA took 30.5s, over 20s, allowed: slow on purpose",
			"FAIL p TestB",
		}, nil},
		{"both allowed, one stale", map[string]string{"p TestA": "a", "p TestB": "b", "q TestC": "c", "r TestGone": "d"}, true, []string{
			"q TestC is allowlisted but kept to the budget",
		}, []string{"FAIL", "TestGone"}},
	} {
		var out bytes.Buffer
		ok := report(&out, evs, 20*time.Second, c.allow, 10, "")
		if ok != c.ok {
			t.Errorf("%s: ok = %v, want %v\n%s", c.name, ok, c.ok, out.String())
		}
		for _, w := range c.want {
			if !strings.Contains(out.String(), w) {
				t.Errorf("%s: report lacks %q:\n%s", c.name, w, out.String())
			}
		}
		for _, a := range c.absent {
			if strings.Contains(out.String(), a) {
				t.Errorf("%s: report has %q:\n%s", c.name, a, out.String())
			}
		}
	}
}

func TestReadAllowWantsAReason(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for body, ok := range map[string]bool{
		"# a comment\n\np TestA  # why\n": true,
		"p TestA\n":                       false,
		"p TestA #  \n":                   false,
		"TestA # why\n":                   false,
	} {
		f := dir + "/allow.txt"
		if err := writeFile(f, body); err != nil {
			t.Fatal(err)
		}
		if _, err := readAllow(f); (err == nil) != ok {
			t.Errorf("readAllow(%q) err = %v, want ok %v", body, err, ok)
		}
	}
}

func writeFile(path, body string) error { return os.WriteFile(path, []byte(body), 0o644) }

// The report names the load at the start and the end beside the slowest
// tests, so an over is read against a busy box.
func TestReportLoad(t *testing.T) {
	t.Parallel()
	f := t.TempDir() + "/loadavg"
	if err := os.WriteFile(f, []byte("41.50 38.20 30.00 3/900 12345\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := loadavgFile
	loadavgFile = f
	got := loadavg()
	loadavgFile = old
	if got != "41.50 38.20 30.00" {
		t.Fatalf("loadavg = %q", got)
	}
	var out bytes.Buffer
	report(&out, parse(strings.NewReader(sample)), time.Minute, nil, 10, loadLine("1.00 2.00 3.00", got))
	if want := "load average (1, 5, 15 min) at the start 1.00 2.00 3.00, at the end 41.50 38.20 30.00"; !strings.Contains(out.String(), want) {
		t.Fatalf("report:\n%s\nwant %q", out.String(), want)
	}
	if loadLine("", "") != "" {
		t.Fatal("no load known: a line anyway")
	}
}

// A cached package's tests replay the times of the run that was cached:
// they are not this run's, so the report lists none of them.
func TestReportLeavesOutACachedPackagesTests(t *testing.T) {
	t.Parallel()
	const j = `{"Action":"pass","Package":"c","Test":"TestOld","Elapsed":78.5}
{"Action":"output","Package":"c","Output":"ok  \tc\t(cached)\n"}
{"Action":"pass","Package":"c","Elapsed":0}
{"Action":"pass","Package":"p","Test":"TestNew","Elapsed":2}
{"Action":"output","Package":"p","Output":"ok  \tp\t2.1s\n"}
{"Action":"pass","Package":"p","Elapsed":2.1}
`
	var out bytes.Buffer
	if !report(&out, parse(strings.NewReader(j)), 30*time.Second, nil, 10, "") {
		t.Errorf("a cached test's old time failed the budget:\n%s", out.String())
	}
	if s := out.String(); strings.Contains(s, "TestOld") || !strings.Contains(s, "p TestNew") {
		t.Errorf("report:\n%s", s)
	}
}

// -budget 0 lists the slowest and fails nothing.
func TestReportBudgetZeroListsOnly(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if !report(&out, parse(strings.NewReader(sample)), 0, nil, 5, "") {
		t.Errorf("-budget 0 failed:\n%s", out.String())
	}
	if s := out.String(); strings.Contains(s, "FAIL") || !strings.Contains(s, "p TestA") {
		t.Errorf("report:\n%s", s)
	}
}
