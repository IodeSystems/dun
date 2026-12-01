package ctl

import (
	"testing"
	"time"
)

// plan close waits its check's limit and a margin, so the server answers first.
func TestCloseWaitCoversCheckTimeout(t *testing.T) {
	var v Verb
	for _, c := range Verbs {
		if c.Method == "plan.close" {
			v = c
		}
	}
	none := func(string) string { return "" }
	if got := v.WaitFor(map[string]any{}, none); got != DefaultCheckTimeout+waitMargin {
		t.Errorf("default wait %s", got)
	}
	if got := v.WaitFor(map[string]any{"check_timeout": "10m"}, none); got != 10*time.Minute+waitMargin {
		t.Errorf("--check-timeout wait %s", got)
	}
	env := func(k string) string {
		if k == "DUN_CHECK_TIMEOUT" {
			return "20m"
		}
		return ""
	}
	if got := v.WaitFor(map[string]any{}, env); got != 20*time.Minute+waitMargin {
		t.Errorf("env wait %s", got)
	}
}
