package acp

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A provider wait reaches the editor as a thought, so a resend chain that
// sleeps for minutes does not look like a hang.
func TestRetryShownAsThought(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	<-r.d.creates
	r.ed.take()
	ch := r.prompt(sid, "go")
	r.d.next()
	const line = "provider failed (native: error), resending 2/10 in 8s"
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "go"}, &proto.Turn{Kind: "user"},
		&proto.Retry{Scope: "provider", Kind: "provider_fail", Attempt: 2, Text: line},
		&proto.Message{Role: "assistant", Content: "ok"}, &proto.Done{})
	if res := waitPrompt(t, ch); res.err != nil {
		t.Fatalf("prompt: %+v", res)
	}
	var thought []string
	for _, u := range r.ed.take() {
		if u.AgentThoughtChunk != nil {
			thought = append(thought, u.AgentThoughtChunk.Content.Text.Text)
		}
	}
	if got := strings.Join(thought, ""); !strings.Contains(got, line) {
		t.Errorf("thought %q: want the retry line", got)
	}
}

// A turn-scope retry after streamed text puts a visible notice in the reply:
// the editor cannot unsend the text. With no text yet, only the thought.
func TestTurnRetryNoticeOnlyAfterText(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tokens bool
	}{{"after text", true}, {"no text yet", false}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			sid := r.newSession()
			<-r.d.creates
			r.ed.take()
			ch := r.prompt(sid, "go")
			r.d.next()
			evs := []any{&proto.UserEcho{ID: "m1", Content: "go"}, &proto.Turn{Kind: "user"}}
			if tc.tokens {
				evs = append(evs, &proto.Token{Text: "partial"})
			}
			evs = append(evs, &proto.Retry{Scope: "turn", Kind: "interrupted", Attempt: 1, Text: "interrupted"},
				&proto.Message{Role: "assistant", Content: "ok"}, &proto.Done{})
			r.d.emit(evs...)
			if res := waitPrompt(t, ch); res.err != nil {
				t.Fatalf("prompt: %+v", res)
			}
			var text []string
			for _, u := range r.ed.take() {
				if u.AgentMessageChunk != nil {
					text = append(text, u.AgentMessageChunk.Content.Text.Text)
				}
			}
			got := strings.Join(text, "")
			has := strings.Contains(got, "[connection lost; retrying the reply (attempt 2)")
			if has != tc.tokens {
				t.Errorf("message text %q: notice present = %v, want %v", got, has, tc.tokens)
			}
		})
	}
}
