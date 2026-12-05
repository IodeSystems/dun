package harness

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/foldfix"
)

// foldfixdump.go — DUN_FOLD_DUMP=<dir> writes a fold fixture (internal/foldfix)
// at every fold, as the fold begins: the store's entries exactly as the fold
// reads them, the budget arithmetic, and the ask and plan a fold is told. A
// trial's event log is not the store (foldfix.FromEvents says what a cut from
// it loses); this is. One gzip file per fold, <dir>/fold-<session>-<n>.json.gz.
// Off when unset: a dump is the whole history, and history can be large.
//
// Not carried: a ShapeHint the Session put on the build's context (a window
// the endpoint reported after a refusal, or a measured undercount), which can
// shrink the budget below the one recorded here.

func (h *Harness) dumpFoldFixture() {
	dir := os.Getenv("DUN_FOLD_DUMP")
	if dir == "" || h.store == nil {
		return
	}
	entries, err := h.store.Context(context.Background(), "dun")
	if err != nil {
		log.Printf("dun: DUN_FOLD_DUMP: %v", err)
		return
	}
	h.foldDumps++
	f := &foldfix.Fixture{
		Name:          fmt.Sprintf("fold-%s-%d", h.sessionTag(), h.foldDumps),
		Source:        "DUN_FOLD_DUMP",
		At:            time.Now().UTC().Format(time.RFC3339Nano),
		Window:        h.windowTokens(),
		Reserve:       outputReserve(),
		Overhead:      h.meter.Overhead(),
		CharsPerToken: h.meter.CharsPerToken(),
		FoldKeepPct:   foldKeepPct,
		LODChars:      lodChars(),
	}
	if sh := h.shaper; sh != nil {
		f.Budget = sh.Policy.BudgetTokens
		f.PreserveLastMessages = sh.Policy.PreserveLastMessages
		f.PreserveLastToolCalls = sh.Policy.PreserveLastToolCalls
		f.System = sh.SessionPrefix.System
	}
	a := h.askNow()
	f.Ask = a.text
	for _, l := range a.later {
		f.Later = append(f.Later, l.text)
	}
	if g, err := (planStore{h}).View(context.Background()); err == nil {
		for _, n := range g.Nodes {
			if strings.Contains(n.Details, askTag) {
				continue
			}
			f.Plan = append(f.Plan, foldfix.PlanRow{Title: n.Title, Status: string(n.Status), DoneWhen: n.DoneWhen})
		}
	}
	f.Effort = string(h.foldOpts().Effort)
	for _, e := range entries {
		f.Entries = append(f.Entries, foldfix.FromAgent(e))
	}
	path := filepath.Join(dir, f.Name+".json.gz")
	if err := f.Save(path); err != nil {
		log.Printf("dun: DUN_FOLD_DUMP: %v", err)
		return
	}
	log.Printf("dun: DUN_FOLD_DUMP: wrote %s (%d entries)", path, len(entries))
}

// sessionTag names the session in a dump's file name.
func (h *Harness) sessionTag() string {
	if s := h.cfg.SessionFile; s != "" {
		return strings.TrimSuffix(filepath.Base(s), ".jsonl")
	}
	return "session"
}
