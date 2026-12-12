//go:build unix

package dundcli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseEtime(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"00:07":      7 * time.Second,
		"12:34":      12*time.Minute + 34*time.Second,
		"01:02:03":   time.Hour + 2*time.Minute + 3*time.Second,
		"2-01:00:00": 49 * time.Hour,
		"":           0,
		"garbage":    0,
		"1-xx:00:00": 0,
	} {
		if got := parseEtime(in); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

// A client's "not answering" names the socket, whether dund's process
// lives (and how long it has), when its log last moved and its last line,
// and what to run.
func TestNotAnsweringSaysTheProcessAndTheLog(t *testing.T) {
	resetPidLock(t)
	home := t.TempDir()
	live := os.Getppid()
	held := holdLock(t, filepath.Join(home, "dund.pid"), live)
	defer held.Close()
	if err := os.WriteFile(filepath.Join(home, "dund.log"), []byte("first\nraglit: queue x: job 1: sql: database is closed\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := Process(home)
	if p.PID != live || !p.Alive || p.LogLast != "raglit: queue x: job 1: sql: database is closed" {
		t.Fatalf("process: %+v", p)
	}
	msg := NotAnswering(home, time.Date(2026, 12, 11, 20, 6, 0, 0, time.Local)).Error()
	for _, want := range []string{"dund isn't answering at " + Socket(home), "(since 20:06:00)",
		"pid " + strconv.Itoa(live) + ") exists", "dund.log last written", "watchdog", "run `dun doctor`"} {
		if !strings.Contains(msg, want) {
			t.Errorf("lacks %q: %s", want, msg)
		}
	}
	held.Close()
	if msg := NotAnswering(home, time.Now()).Error(); !strings.Contains(msg, "which is gone") {
		t.Errorf("a gone process: %s", msg)
	}
}
