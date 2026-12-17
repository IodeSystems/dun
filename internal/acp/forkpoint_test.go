package acp

import (
	"encoding/json"
	"testing"

	"github.com/iodesystems/dun/internal/tasksvc"
	"github.com/iodesystems/dun/proto"
)

// An ask fork's replay marks its fork point: the brief, tagged, as a
// session_info_update the desk folds the owner's conversation above; any
// other notification stays out.
func TestReplay_ForkPoint(t *testing.T) {
	if askForkTag != tasksvc.AskForkTag {
		t.Fatalf("the tag: %q, tasksvc's %q", askForkTag, tasksvc.AskForkTag)
	}
	out := replayItems([]proto.HistoryItem{
		{Kind: "user", Content: "the owner's"},
		{Kind: "notification", Content: "[background] done"},
		{Kind: "notification", Content: "[ask discussion] brief", Tag: tasksvc.AskForkTag},
		{Kind: "user", Content: "why?"},
	}, "/w")
	if len(out) != 3 || out[1].SessionInfoUpdate == nil {
		t.Fatalf("updates: %+v", out)
	}
	b, _ := json.Marshal(out[1])
	var v struct {
		Meta map[string]struct {
			Brief string `json:"brief"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(b, &v)
	if v.Meta[forkPointKey].Brief != "[ask discussion] brief" {
		t.Fatalf("the marker: %s", b)
	}
}
