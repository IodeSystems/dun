package ctl

import (
	"testing"
	"time"
)

// A verb with a WaitParam waits that and a margin, so the server answers
// first; with none given, its Timeout.
func TestWaitParamCoversTheWait(t *testing.T) {
	var v Verb
	for _, c := range Verbs {
		if c.Method == "ask" {
			v = c
		}
	}
	none := func(string) string { return "" }
	if got := v.WaitFor(map[string]any{}, none); got != AskWait {
		t.Errorf("default wait %s", got)
	}
	if got := v.WaitFor(map[string]any{"timeout": "5m"}, none); got != 5*time.Minute+waitMargin {
		t.Errorf("--timeout wait %s", got)
	}
}
