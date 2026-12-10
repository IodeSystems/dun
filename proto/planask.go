package proto

import "strings"

// AskTag marks the plan node that holds the person's current ask (the
// fold keeps it there, harness/fold.go). It is bookkeeping, not a step: no
// count of open work includes it, or every session would end "left open:
// Current ask (doing)" and the quiet wake would fire on it (Carl 2026-12-09).
const AskTag = "[fold-ask]"

// IsAskNode reports whether a plan node's details mark it as the ask node.
func IsAskNode(details string) bool { return strings.Contains(details, AskTag) }
