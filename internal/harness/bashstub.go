package harness

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/agent"

	"github.com/iodesystems/dun/internal/numfmt"
)

// Old bash output: a stub in the prompt, the whole text in a file.
//
// aw4 i_1m99g3s3m9qw91121yv5f0, improvement 2 (approved 2026-12-07): an
// analytical session's `snow sql` results landed at 10-20k characters each,
// under the 20k clip (execInlineMax), and twelve of them took the window from
// 65k to 230k tokens. Every one rode every later request whole.
//
// What already existed, and why none of it reached this:
//   - LOD stubs (agentkit ShaperPolicy.LODTruncateAboveChars, 4000 here) are
//     a rung of the budget ladder: they render only when the prompt is over
//     the shape target, or below a stepped boundary once a fold has happened
//     (FoldMidLOD). On a big window (that session's was far past 230k) the
//     target is never reached, so they never fire. Their stub also names an
//     event_id none of the model's tools reads, so the stubbed middle cannot be got back.
//     Tuning them to fire early (AlwaysLOD) would stub every tool's results,
//     reads included, at a boundary that moves every round.
//   - The pre-fold clip (foldclip.go) runs only just before a fold, on
//     entries over a twelfth of the budget, and rewrites the store.
//   - The window note (recap.go) only suggests `dunctl recap`.
// So this is its own rule, by age rather than by pressure, and render-time:
// the Shaper reads the session through bashStubStore, which hands it a copy
// of each old, large bash result as a stub. The stored entry is unchanged, so
// a recap, the session file and the UI keep the whole text.
//
// The stub keeps the first and last lines (a command's header, its verdict
// and [exit: N]) and names the file holding the whole output: the path the
// 20k clip already saved it to when there is one, else a file written now
// (saveBoth: the isolation tmp, which read opens without asking, the same
// place the clip spills to). Nothing is stubbed that is not saved first.
//
// The Shaper measures what it sends, so its budget, LOD and fold see the stubs
// too; a fold summarizes the stub, whose path stays in the summary's reach.

// bashStubChars: a bash result longer than this is stubbed once old. ~2k
// tokens; the stub is ~2.2k chars (bashStubHead+Tail and its note), so a
// result just over the threshold still sheds most of its size, and the
// 10-20k results the issue measured shed 80-90%. Below it the saving is not
// worth a read to get the text back.
const bashStubChars = 8000

// bashStubRounds: a result is stubbed once this many model rounds have
// followed it. 4, as old media (mediaStubRounds): the model acts on an output
// in the round after it and refers back over the next few; past that it has
// written down what it needed. The boundary is stepped (bashStubStep), so in
// practice a result is 4 rounds old or more when it is stubbed.
const bashStubRounds = 4

// bashStubStep is the boundary's step in entries when the Shaper's LODStep is
// unset: agentkit's default (defaultLODStep, 24). Between steps the stubbed
// prefix does not change, so the prompt cache breaks once a step, not every
// round, as for media and FoldMidLOD.
const bashStubStep = 24

// bashStubHead and bashStubTail are how much of the output a stub keeps,
// cut back to whole lines: the pre-fold clip's sizes (clipHead, clipTail).
const (
	bashStubHead = clipHead
	bashStubTail = clipTail
)

// bashStubMark opens a stub.
const bashStubMark = "[dun: old bash output, "

// bashStubTools are the tools whose results this stubs: dun's bash, and
// exec, its name in the legacy profile.
var bashStubTools = map[string]bool{toolBash: true, "exec": true}

// savedTo finds the file the 20k clip saved the whole output to
// (capExecOutputAs), so a clipped result is not saved again as its clipped self.
var savedTo = regexp.MustCompile(`characters elided — saved to (\S+) — `)

// bashStubs memoizes the file each stubbed result's text was saved to, by
// tool call id, so a build does not rewrite it.
type bashStubs struct {
	mu    sync.Mutex
	paths map[string]string
}

// bashStubStore is the Shaper's view of the session: the store, with old
// large bash results stubbed. Only Context differs.
type bashStubStore struct {
	agent.Store
	h    *Harness
	step func() int // the boundary step in entries
}

func (s bashStubStore) Context(ctx context.Context, sessionID string) ([]agent.Entry, error) {
	es, err := s.Store.Context(ctx, sessionID)
	if err != nil {
		return es, err
	}
	step := bashStubStep
	if s.step != nil {
		if n := s.step(); n > 0 {
			step = n
		}
	}
	return s.h.stubOldBash(es, step), nil
}

// shaperStore is the Store the Shaper reads through.
func (h *Harness) shaperStore(sh *agent.Shaper) agent.Store {
	return bashStubStore{Store: h.store, h: h, step: func() int { return sh.Policy.LODStep }}
}

// stubOldBash returns a copy of entries, in their order, with each bash result
// over bashStubChars that bashStubRounds rounds have followed (stepped by step)
// replaced by its stub. Age is counted in the order the Shaper sorts them
// (agentkit's sortEntries); the order returned is the store's, which the
// Shaper sorts anyway and the window note's turnStart reads as it is. The
// input is not written.
func (h *Harness) stubOldBash(in []agent.Entry, step int) []agent.Entry {
	es := append([]agent.Entry(nil), in...)
	order := make([]int, len(es))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		x, y := es[order[a]], es[order[b]]
		if x.CreatedAt != y.CreatedAt {
			return x.CreatedAt < y.CreatedAt
		}
		return x.ID < y.ID
	})
	sorted := make([]agent.Entry, len(es))
	for k, i := range order {
		sorted[k] = es[i]
	}
	b := bashStubBoundary(sorted, step)
	for _, i := range order[:b] {
		e := es[i]
		if e.Kind != agent.KindToolResult || !bashStubTools[e.ToolName] || len(e.Content) <= bashStubChars ||
			len(e.Parts) > 0 || strings.HasPrefix(e.Content, bashStubMark) {
			continue
		}
		path := h.bashStubFile(e)
		if path == "" {
			continue // nothing is cut that is not saved first
		}
		if c := bashStub(e.Content, path); len(c) < len(e.Content) {
			es[i].Content = c
		}
	}
	return es
}

// bashStubBoundary is the index before which results are old enough: the
// start of the bashStubRounds-th newest round, rounded down to a multiple of
// step. A round is one model reply, counted as agentkit's mediaBoundary does.
func bashStubBoundary(es []agent.Entry, step int) int {
	var starts []int
	for i, e := range es {
		switch e.Kind {
		case agent.KindAssistant:
			starts = append(starts, i)
		case agent.KindToolCall:
			if i == 0 || (es[i-1].Kind != agent.KindAssistant && es[i-1].Kind != agent.KindToolCall) {
				starts = append(starts, i)
			}
		}
	}
	if len(starts) < bashStubRounds {
		return 0
	}
	return starts[len(starts)-bashStubRounds] / step * step
}

// bashStubFile is the file that holds e's whole output, "" when none can be
// written.
func (h *Harness) bashStubFile(e agent.Entry) string {
	if m := savedTo.FindStringSubmatch(e.Content); m != nil {
		return m[1] // clipped at 20k: the whole output is already saved
	}
	key := e.ToolCallID
	if key == "" {
		key = e.ID
	}
	h.bashStubs.mu.Lock()
	defer h.bashStubs.mu.Unlock()
	if p, ok := h.bashStubs.paths[key]; ok {
		return p
	}
	p := h.saveBoth("bash-"+fileSafe(key)+".out", []byte(e.Content))
	if p != "" {
		if h.bashStubs.paths == nil {
			h.bashStubs.paths = map[string]string{}
		}
		h.bashStubs.paths[key] = p
	}
	return p
}

// fileSafe makes an id one file name (unsafeName: mcpdocs.go).
func fileSafe(s string) string {
	s = unsafeName.ReplaceAllString(filepath.Base(s), "_")
	if s == "" || s == "." || s == ".." {
		return "result"
	}
	return s
}

// bashStub is out's stub: a note naming path, the first lines, the last lines.
func bashStub(out, path string) string {
	h := safeCut(out[:bashStubHead])
	if i := strings.LastIndexByte(h, '\n'); i > 0 {
		h = h[:i+1]
	}
	t := safeCutFront(out[len(out)-bashStubTail:])
	if i := strings.IndexByte(t, '\n'); i >= 0 && i < len(t)-1 {
		t = t[i+1:]
	}
	return fmt.Sprintf("%s%s characters, %d or more rounds old; the whole output is in %s: read it with %s({path:%q, grep:\"…\"}) or a line range]\n%s…[%s characters not shown]…\n%s",
		bashStubMark, numfmt.Grouped(len(out)), bashStubRounds, path, toolRead, path, h,
		numfmt.Grouped(len(out)-len(h)-len(t)), t)
}
