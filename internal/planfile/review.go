package planfile

import (
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
)

// A step's critic (docs/product.md F21; docs/plan-format.md "review";
// docs/notes/complete-ask-and-critic.md). `review: critic` on a step:
// once its child reports and its done-when check passed, dun spawns a
// critic that reads the change against the step's done when and a
// checklist, never the child's report, before the join closes the step.
// `critic:` is dun's: the latest verdict line, which the desk's step row
// shows. A model's edit of it is not refused; dun writes it again at the
// next verdict.
const (
	MetaReview = "review"
	MetaCritic = "critic"
)

// ReviewCritic is the review field's one value.
const ReviewCritic = "critic"

func init() { dunFields = append(dunFields, MetaReview, MetaCritic) }

// Reviewed: n asks for a critic (review: critic).
func Reviewed(n *taskgraph.Node) bool {
	return strings.EqualFold(strings.TrimSpace(meta(n, MetaReview)), ReviewCritic)
}

// Critic is n's latest critic verdict line ("" none yet).
func Critic(n *taskgraph.Node) string { return meta(n, MetaCritic) }
