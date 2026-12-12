package ragd

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/raglit"
)

// A set the caps closed and a search or ingest reopened is worked by the
// runner on its open Store. raglit's Runner keeps a Worker per index name
// for good; under the same name it went on with the closed Store, and every
// job queued in the reopened index failed at once with "sql: database is
// closed" (2026-12-11). storeSubset names a reopened index anew.
func TestRunnerWorksAReopenedSet(t *testing.T) {
	c := newCapsHost(t, Caps{MaxOpen: 10, IdleClose: 10 * time.Minute})
	h := c.Host
	var mu sync.Mutex
	var logs []string
	logf := func(f string, a ...any) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(f, a...))
		mu.Unlock()
	}
	r := &raglit.Runner{
		Stores:    storeSubset{h, []string{"code", "docs"}},
		NewWorker: func(s *raglit.Store) (*raglit.Worker, error) { return h.meteredWorker(s, h.models), nil },
		Runners:   1,
		Logf:      logf,
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.Start(ctx)
	t.Cleanup(func() { cancel(); r.CutOff(); <-r.Done() })
	h.runners = append(h.runners, r) // drainNow leaves the queue to it

	ingest(t, h, proto.RagIngest{Project: "a", Index: "docs", Path: writeDoc(t, "one.md", "# one\n\nfirst harbor zeppelin\n")})
	c.advance(11 * time.Minute)
	c.Sweep()
	if c.open() != "" {
		t.Fatalf("the set was not closed: %s", c.open())
	}
	// Reopened by the ingest; the runner's worker for "a/docs" holds the
	// closed Store.
	ingest(t, h, proto.RagIngest{Project: "a", Index: "docs", Path: writeDoc(t, "two.md", "# two\n\nsecond walrus quokka\n")})
	if hits := search(t, h, proto.RagSearch{Project: "a", Index: "docs", Query: "quokka"}); len(hits.Hits) == 0 {
		t.Fatal("the reopened set's document is not searchable")
	}
	mu.Lock()
	defer mu.Unlock()
	for _, l := range logs {
		if strings.Contains(l, "database is closed") {
			t.Errorf("the runner used a closed store: %s", l)
		}
	}
}
