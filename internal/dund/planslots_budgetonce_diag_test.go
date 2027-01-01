package dund

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// TestPlanSlots_BudgetOnceDiag mirrors TestPlanSlots_BudgetOnce and
// attributes a second budget ask in the same run, on one monotonic
// clock, from the budgetTrace hook (planslots.go):
//
//   - stale trip: a trip (noteSpend-trip or checkUp-trip) enqueued
//     before the "Keep going this once" answer, whose budgetTrip puts
//     its ask after the answer with Once still true;
//   - slot given back: an answerNext-released or planHeld-released
//     between the answer and the second trip's enqueue, so the fresh
//     spend trips because Once was cleared, not because a trip was
//     stale;
//   - duplicate trip source: a fresh trip enqueued after the answer
//     with Once still true and no release in between.
//
// On a second ask it writes the whole timestamped trace to
// diag-budget-trace.log and fails. On a clean run it logs one
// diag-window line: whether a release cleared Once between the answer
// and the spend 1.8 noteSpend.
func TestPlanSlots_BudgetOnceDiag(t *testing.T) {
	planCaps(t, 3, 0)
	svc, sp, from := planSvc(t)
	one := 1.0
	id := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir(), Budget: &one}).ID
	testwait.Until(t, "the kickoff", 0, func() bool { return kickedOff(sp, id) })

	t0 := time.Now()
	var mu sync.Mutex
	var events []string
	rec := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, fmt.Sprintf("t=+%s "+format, append([]any{time.Since(t0).Round(time.Microsecond)}, args...)...))
	}
	prev := budgetTrace
	budgetTrace = func(site, sid string, paused string, once bool, spent float64) {
		if sid == id {
			rec("%s paused=%q once=%v spent=%v", site, paused, once, spent)
		}
	}
	t.Cleanup(func() { budgetTrace = prev })

	budgetAsk := func(not string) proto.StepAsk {
		var ask proto.StepAsk
		testwait.Until(t, "a budget ask", 0, func() bool {
			for _, a := range svc.PlanList(alice).Asks {
				if a.Session == id && a.Budget && a.ID != not {
					ask = a
					return true
				}
			}
			return false
		})
		return ask
	}
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "spend 1.5"})); err != nil {
		t.Fatal(err)
	}
	ask := budgetAsk("")
	rec("first ask seen id=%s", ask.ID)
	if _, err := svc.PlanAnswer(alice, proto.PlanAnswer{ID: ask.ID, Choice: plansvc.BudgetOnce}); err != nil {
		t.Fatal(err)
	}
	rec("answer returned")
	waitRecord(t, sp, "user "+id+": [plan budget]")
	// More spend in this run: no ask.
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "spend 1.8"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+id+": spend 1.8")
	var second proto.StepAsk
	if testwait.Within(200*time.Millisecond, func() bool {
		for _, a := range svc.PlanList(alice).Asks {
			if a.Session == id && a.Budget {
				second = a
				return true
			}
		}
		return false
	}) {
		rec("second ask seen id=%s first=%s", second.ID, ask.ID)
		mu.Lock()
		defer mu.Unlock()
		var b strings.Builder
		fmt.Fprintf(&b, "second ask in the same run: first=%s second=%s\n", ask.ID, second.ID)
		// Classify from the ordered trace: the second ask event's Once
		// and whether a release or a fresh trip sits between the answer
		// and it.
		answerAt, releasedAfter, tripAfter := -1, 0, 0
		var secondAskOnce *bool
		asks := 0
		for i, e := range events {
			switch {
			case strings.Contains(e, " answer paused="):
				answerAt = i
			case strings.Contains(e, " ask paused="):
				asks++
				if asks == 2 {
					v := strings.Contains(e, " once=true")
					secondAskOnce = &v
				}
			}
		}
		if answerAt >= 0 {
			for _, e := range events[answerAt+1:] {
				if strings.Contains(e, "-released") {
					releasedAfter++
				}
				if strings.Contains(e, "noteSpend-trip") || strings.Contains(e, "checkUp-trip") {
					tripAfter++
				}
			}
		}
		class := "unclassified"
		switch {
		case secondAskOnce != nil && !*secondAskOnce && releasedAfter > 0 && tripAfter > 0:
			class = "slot-given-back-then-fresh-trip"
		case secondAskOnce != nil && *secondAskOnce:
			class = "stale-trip"
		case tripAfter > 0:
			class = "fresh-trip-despite-once"
		}
		fmt.Fprintf(&b, "class=%s released_after_answer=%d trip_after_answer=%d second_ask_once=%v\ntrace:\n", class, releasedAfter, tripAfter, secondAskOnce)
		for _, e := range events {
			b.WriteString(e + "\n")
		}
		_ = os.WriteFile("diag-budget-trace.log", []byte(b.String()), 0o600)
		t.Fatalf("%s", b.String())
	}
	// Clean run: did a release clear Once between the answer and the
	// spend 1.8 noteSpend (the window the flake needs)?
	mu.Lock()
	answerAt, noteAt := -1, -1
	for i, e := range events {
		if answerAt < 0 && strings.Contains(e, " answer paused=") {
			answerAt = i
		}
		if answerAt >= 0 && noteAt < 0 && strings.Contains(e, "noteSpend-") {
			noteAt = i
		}
	}
	between, after := 0, 0
	for _, e := range events {
		if strings.Contains(e, "-released") {
			after++
		}
	}
	if answerAt >= 0 && noteAt >= 0 {
		for _, e := range events[answerAt+1 : noteAt] {
			if strings.Contains(e, "-released") {
				between++
			}
		}
	}
	mu.Unlock()
	t.Logf("diag-window: released_between_answer_and_1.8_noteSpend=%d released_after_answer=%d events=%d", between, after, len(events))
}

// TestPlanSlots_BudgetTripAsksAfterAnAnswer stages the post-answer
// state (Paused cleared, Once set, as budgetAnswer leaves it) and calls
// budgetTrip directly: it still puts a budget ask, because budgetTrip
// re-checks neither Paused nor Once before AskPerson. A trip enqueued
// before the answer and run after it therefore re-asks; the enqueue
// guards (Paused, tripping, Once in Over) are the only thing standing
// between that and the second ask. The dev fix re-validates here.
func TestPlanSlots_BudgetTripAsksAfterAnAnswer(t *testing.T) {
	planCaps(t, 3, 0)
	svc, sp, from := planSvc(t)
	one := 1.0
	id := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir(), Budget: &one}).ID
	testwait.Until(t, "the kickoff", 0, func() bool { return kickedOff(sp, id) })
	ses, _ := svc.Get(alice, id)
	ses.actMu.Lock()
	ses.spend.Paused, ses.spend.Once = "", true
	ses.actMu.Unlock()
	svc.budgetTrip(ses)
	// Raw store, not PlanList: PlanList prunes a budget ask whose
	// Paused is cleared (plansvc.StillOpen), so the ask is only
	// visible there in the one listing whose reads it lands during.
	testwait.Until(t, "a budget ask after the answer", 0, func() bool {
		return slices.ContainsFunc(svc.asks.All(), func(r plansvc.Rec) bool { return r.Session == id && r.Budget })
	})
}
