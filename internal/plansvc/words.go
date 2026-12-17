package plansvc

import "strings"

// FileWords puts a message written for dun's engine (its dunctl verbs) in
// the plan file's words, for an agent that has no dunctl and edits the
// file with its own tools (the ACP gateway's agents).
var FileWords = strings.NewReplacer(
	"dunctl plan show", "plan.md's contents block",
	"dunctl plan add", "a new step in plan.md",
	"dunctl plan start", "[>] in plan.md: step",
	"dunctl plan close", "[x] with account: in plan.md: step",
	"dunctl plan block", "[!] with reason: in plan.md: step",
	"dunctl plan drop", "[-] with reason: in plan.md: step",
	"dunctl plan reopen", "[ ] with reason: in plan.md: step",
	"dunctl plan needs", "the needs: line in plan.md: step",
	"dunctl plan ask", "ask: on the step in plan.md: step",
	"dunctl plan import", "a whole plan.md",
	"--account ", "account: ", "--reason ", "reason: ", "--check-timeout ", "check timeout ", "--blocked-by ", "blocked by: ",
	"--ready-when ", "ready when: ", "--replace", "", "--set ", "needs: ", "--on ", "needs: ",
	"--recommend", "recommend:", "--detail", "options:", "--doc", "doc:", "--pick", "picks:", "--kind", "kind",
	"$DUN_PLAN", "plan.md",
)
