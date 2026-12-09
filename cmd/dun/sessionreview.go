package main

import (
	"context"

	"github.com/iodesystems/dun/internal/harness"
)

// sessionReviewCmd is /session-review's answer: the review of session
// verb ("" this one), or with verb extract the drafts of its skills
// (harness/sessionreview.go).
func sessionReviewCmd(ctx context.Context, h *harness.Harness, verb, rest string) string {
	if verb == "extract" {
		out, err := h.ReviewExtract(ctx, rest)
		if err != nil {
			return "session review: " + err.Error()
		}
		return "session review, skills:\n" + out
	}
	rv, err := h.ReviewSession(ctx, verb)
	if err != nil {
		return "session review: " + err.Error()
	}
	return rv.Message()
}
