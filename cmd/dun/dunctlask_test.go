package main

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A session's `dunctl ask` (a bash call, then its ask) ends a
// dun_start/dun_wait reply as "asking", with the question and options;
// dun_answer's answer (it names no ask id) is that question's.
func TestMCP_DunctlAsk(t *testing.T) {
	r := mcpReply{session: "s1"}
	cmd := `dunctl ask "Which db?" --option Postgres --pros p --cons c --risks none --option SQLite --pros p --cons c --risks none --recommend SQLite --tldr t --why w --file f.go`
	evs := []any{
		&proto.UserEcho{Content: "pick a db"},
		&proto.ToolCall{CallID: "c1", Tool: "exec", Args: map[string]any{"command": cmd}},
		&proto.Ask{AskID: "a1", CallID: "c1", Question: "Which db?", Options: []string{"Postgres", "SQLite"}, Recommended: "SQLite"},
	}
	end := ""
	for i, p := range evs {
		ev := proto.NewEvent(p)
		ev.Session, ev.Seq = "s1", uint64(i+1)
		r.seq = ev.Seq
		if end = r.take(ev, "pick a db"); end != "" {
			break
		}
	}
	out := r.render(end)
	for _, want := range []string{"· asking ·", "question: Which db?", "options: Postgres | SQLite", "answer with dun_answer"} {
		if !strings.Contains(out, want) {
			t.Errorf("reply lacks %q:\n%s", want, out)
		}
	}
	answers := make(chan proto.Answer, 1)
	answers <- proto.Answer{Value: "SQLite"} // dun_answer's: no ask id
	a, err := awaitAnswer(context.Background(), answers, "a1")
	if err != nil || a.Value != "SQLite" {
		t.Fatalf("answer %+v %v", a, err)
	}
}
