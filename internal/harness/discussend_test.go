package harness

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/iodesystems/std/testwait"
)

// The real-model trial (2026-12-28): the end of a discussion reached the
// sub-agent while its `dunctl interpret` still ran; as the person's
// message it freed exec's wait, the call went to the background, and the
// report was "Recorded: you chose Redis." alone. The end's notice waits
// for the call in flight: the call completes, the notice follows its
// result, and the report is whole.
func TestDiscussEnd_WaitsForTheCallInFlight(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	if err := syscall.Mkfifo(gate, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := `{"command":"cat ` + gate + `; echo 'Recorded: you chose Redis. The step is done; your parent is told.'"}`
	runner := &scriptRunner{rounds: []roundFn{
		callRound("c1", "exec", cmd),
		textRound("They asked about Redis; interpret recorded their choice, Redis; nothing revised."),
	}}
	h, _ := startDiscussHost(t, runner, func(c *Config) { c.NonInteractive = false }) // the desk's: no requirement check at the turn's end
	r, err := h.DiscussItem("item:home.html", `{"kind":"refers"}`, true, "Redis, record it")
	if err != nil {
		t.Fatal(err)
	}
	sa := h.agentByID(r.Agent)
	testwait.Until(t, "the call's request", 0, func() bool { return sentAt(runner, 0) != nil })
	// The item answered while the call runs: dund's plan-answer.
	h.endDiscussions("item:home.html", "answered the item in words: you chose Redis.")
	go func() { // the call's answer: the gate opens once its reader is there
		if f, err := os.OpenFile(gate, os.O_WRONLY, 0); err == nil {
			_ = f.Close()
		}
	}()
	testwait.Until(t, "the report's request", 0, func() bool { return sentAt(runner, 1) != nil })
	var tool, after string
	for i, m := range sentAt(runner, 1) {
		if m.Role == "tool" {
			tool = m.Content
			for _, n := range sentAt(runner, 1)[i+1:] {
				after += n.Content
			}
		}
	}
	if !strings.Contains(tool, "Recorded: you chose Redis. The step is done") || strings.Contains(tool, "Handed over early") {
		t.Fatalf("the call was cut short:\n%s", tool)
	}
	if !strings.Contains(tool+after, "The discussion is over") || strings.Index(tool+after, "The discussion is over") < strings.Index(tool+after, "The step is done") {
		t.Fatalf("the end's notice does not follow the call's result:\n%s\n--\n%s", tool, after)
	}
	waitIdle(t, sa)
	testwait.Until(t, "the whole report to the parent", 0, func() bool {
		for _, s := range notices(h) {
			if strings.Contains(s, "report: They asked about Redis; interpret recorded their choice, Redis") {
				return true
			}
		}
		return false
	})
}
