package acp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A dund whose dun was removed under it (dun-acp's updater pruned its
// managed folder, 2026-12-23) fails each prompt with systemd-run's
// "Failed to find executable". The editor gets what that means and the
// fix, with dund's words after.
func TestPromptFailsWithTheFixWhenDundsDunIsGone(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	gone := filepath.Join(t.TempDir(), "v0.26.0-rc.2.dev.585.g14f56ff", "dun")
	said := "engine exited before it listened (exit status 1): Failed to find executable " + gone + ": No such file or directory"
	ch := r.prompt(sid, "hi")
	c := r.d.next()
	for c.Type != "user" {
		c = r.d.next()
	}
	r.d.reply(c, &proto.Ack{Error: said})
	res := waitPrompt(t, ch)
	if res.err == nil {
		t.Fatal("the prompt did not fail")
	}
	msg := res.err.Error()
	for _, want := range []string{"cannot start this session's engine", gone + ", is gone", "Stop dund (kill $(cat ", "send the prompt again", "(dund said: " + said + ")"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("%q lacks %q", msg, want)
		}
	}
}

func TestExplainDundErr(t *testing.T) {
	there := filepath.Join(t.TempDir())
	for _, c := range []struct{ in, want string }{
		{"no such session", "no such session"},
		// The file is there: something else failed, said as dund said it.
		{"Failed to find executable " + there + ": No such file or directory", "Failed to find executable " + there + ": No such file or directory"},
	} {
		if got := explainDundErr(c.in); got != c.want {
			t.Errorf("%q: %q", c.in, got)
		}
	}
	plain := "spawn /gone/dun: fork/exec /gone/dun: no such file or directory"
	if got := explainDundErr(plain); !strings.Contains(got, "/gone/dun, is gone") {
		t.Errorf("fork/exec: %q", got)
	}
}
