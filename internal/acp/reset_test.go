package acp

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// A /clear in dun (ResetEvent) is said in the conversation, for any
// editor, and as _dun/reset, for a desk that folds what came before.
func TestResetMarksTheClear(t *testing.T) {
	r, _ := configRig(t)
	r.ed.take()
	r.ed.takeExt()
	r.d.emit(&proto.ResetEvent{})
	var text string
	var ext []string
	testwait.Eventually(t, func() bool {
		for _, u := range r.ed.take() {
			if u.AgentMessageChunk != nil && u.AgentMessageChunk.Content.Text != nil {
				text += u.AgentMessageChunk.Content.Text.Text
			}
		}
		ext = append(ext, r.ed.takeExt()...)
		return text != "" && len(ext) > 0
	})
	if !strings.Contains(text, "Conversation cleared") {
		t.Fatalf("no visible marker: %q", text)
	}
	found := false
	for _, e := range ext {
		found = found || strings.HasPrefix(e, noteReset+" ")
	}
	if !found {
		t.Fatalf("no %s: %v", noteReset, ext)
	}
}
