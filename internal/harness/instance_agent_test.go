package harness

import (
	"strings"
)

// countStarts is how many times the fake server was started.
func countStarts(log string) int {
	n := 0
	for _, l := range fakeLog(log) {
		if strings.HasPrefix(l, "start ") {
			n++
		}
	}
	return n
}
