package tui

import (
	"strings"
	"testing"
)

// /dund with an op it does not know, or one missing its argument, says how
// to use it and asks dund nothing.
func TestDundSlashUsage(t *testing.T) {
	for _, args := range [][]string{{"bogus"}, {"connect"}, {"pair"}} {
		msg, ok := dundSlash(nil, args)().(dundPeerMsg)
		if !ok || !msg.err || !strings.Contains(msg.text, "/dund [peers | connect") || msg.next != nil {
			t.Fatalf("%v: %+v", args, msg)
		}
	}
}
