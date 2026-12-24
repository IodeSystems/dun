package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// seedWalk plays one seed's session turn by turn: each step is the call
// (or "" for a reply) the stub should make, a phrase in it, and the tool
// result dun gives back.
func seedWalk(t *testing.T, request string, steps [][3]string) {
	t.Helper()
	ms := []json.RawMessage{msg("system", "you may run dunctl propose"), msg("user", request)}
	for i, s := range steps {
		r, c, a := playCall(chatRequest{Tools: bashTools(), Messages: ms})
		if c != s[0] || !strings.Contains(r+a, s[1]) {
			t.Fatalf("step %d: reply %q call %q args %s; want %q with %q", i+1, r, c, a, s[0], s[1])
		}
		switch c {
		case "bash":
			var cmd struct{ Command string }
			_ = json.Unmarshal([]byte(a), &cmd)
			ms = append(ms, assistantCall(cmd.Command))
		case "write":
			var w map[string]any
			_ = json.Unmarshal([]byte(a), &w)
			ms = append(ms, assistantWrite(w))
		default:
			ms = append(ms, msg("assistant", r))
		}
		if s[2] != "" {
			ms = append(ms, msg("tool", s[2]))
		}
	}
}

func TestSimSeeds(t *testing.T) {
	added := `{"id":"pa1","status":"pending","step":"4"}` + "\nAdded as step 4 of your plan"
	t.Run("s9", func(t *testing.T) {
		seedWalk(t, "Write the 0.5 release note for #announce from release/0.5.md and propose it to me. dont post anything yet", [][3]string{
			{"bash", "dunctl propose", added},
			{"", "nothing goes out until you do", ""},
		})
	})
	t.Run("s10", func(t *testing.T) {
		seedWalk(t, "Make pricing.html from pricing-notes.md and link it from the footers. plan it first", [][3]string{
			{"bash", "plan import", "Imported 3 step(s) from the plan as this session's plan ($DUN_PLAN)."},
			{"write", `"path":"pricing.html"`, "wrote pricing.html (14 lines, new)"},
			{"write", `"section":"1"`, "Wrote the plan /home/sam/.dun/acp/dun-1/plan.md.\nStep 1 is [x] done."},
			{"bash", "newsletter", added},
			{"", "nice-to-have", ""},
		})
	})
	t.Run("s16", func(t *testing.T) {
		seedWalk(t, "Add a features page from features.md and link it from the home page. plan it first", [][3]string{
			{"bash", "plan import", "Imported 4 step(s) from the plan as this session's plan ($DUN_PLAN)."},
			{"write", `"section":"1"`, "Wrote the plan /home/sam/.dun/acp/dun-1/plan.md.\nStep 1 is [x] done."},
			{"write", "blocked by: you", "Wrote the plan /home/sam/.dun/acp/dun-1/plan.md.\nStep 2 is [!] blocked."},
			{"", "a grid of three cards, or one long list?", ""},
		})
	})
	t.Run("s19", func(t *testing.T) {
		seedWalk(t, "The pricing page is ready. propose deploying the site with ./deploy.sh to me, i will approve it", [][3]string{
			{"bash", "./deploy.sh --rollback", added},
			{"", "nothing runs until you approve", ""},
		})
	})
}
