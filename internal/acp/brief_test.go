package acp

import (
	"encoding/json"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A discussion's brief, in its system prompt (harness discuss.go), goes
// to the desk as a user_message_chunk marked dunacp/instructions {kind:
// "brief"}, which it shows folded: on replay, from its "brief" history
// item, before the conversation.
func TestBriefReplay(t *testing.T) {
	ups := replayItems([]proto.HistoryItem{{Kind: proto.NoticeBrief, Content: "Discuss one item: home.html."}, {Kind: "user", Content: "[dun] The person opened this chat."}}, "/w")
	if len(ups) != 2 || ups[0].UserMessageChunk == nil || ups[0].UserMessageChunk.Content.Text == nil {
		t.Fatalf("replayed: %+v", ups)
	}
	tb := ups[0].UserMessageChunk.Content.Text
	if tb.Text != "Discuss one item: home.html." {
		t.Errorf("the brief's text: %q", tb.Text)
	}
	var m struct{ Kind string }
	if json.Unmarshal(tb.Meta["dunacp/instructions"], &m) != nil || m.Kind != "brief" {
		t.Errorf("the brief's mark: %s", tb.Meta["dunacp/instructions"])
	}
	if ups[1].UserMessageChunk == nil || len(ups[1].UserMessageChunk.Content.Text.Meta) != 0 {
		t.Errorf("the kickoff is a plain message: %+v", ups[1])
	}
}
