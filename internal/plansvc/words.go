package plansvc

import "strings"

// FileWords puts a message written for dun's engine in the plan file's
// words, for an agent that has no dunctl and edits the file with its own
// tools (the ACP gateway's agents). The engine's messages name the file's
// own forms already ([x] with account: on step N in $DUN_PLAN); what is
// left is the file's path and the verbs that only read or import.
var FileWords = strings.NewReplacer(
	"dunctl plan show", "plan.md's contents block",
	"dunctl plan import", "a whole plan.md",
	"--replace", "",
	"$DUN_PLAN", "plan.md",
)
