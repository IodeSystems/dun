package ragd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// A search never waits behind ingest embedding: with every ingest embed
// request held open by the model, so every admission slot of the embed
// model is taken, a hybrid search still embeds its query and answers.
func TestSearchDoesNotWaitForIngestAdmission(t *testing.T) {
	var hold atomic.Bool
	var held atomic.Int32
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		query := len(req.Input) == 1 && strings.HasPrefix(req.Input[0], "search_query: ")
		// Only embed calls are held and counted. The client's metadata probes
		// (GET /props, /tokenize, ...) come at times of their own; held, a
		// late one moved the count after the wait below had settled, which
		// read as the probe reaching the model (held 1 -> 2;
		// i_1m8a2s3394vz0513xc8knq, 2026-12-07).
		if hold.Load() && !query && r.URL.Path == "/v1/embeddings" {
			held.Add(1)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		var data []map[string]any
		for i, s := range req.Input {
			data = append(data, map[string]any{"index": i, "embedding": hashVec(s, 8)})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(ts.Close)
	h := openWithRunner(t, t.TempDir(), ts.URL, "nomic-embed-text", "")
	t.Cleanup(func() { h.Close(time.Second) })
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	t.Cleanup(free) // before Close (cleanups run last first)

	ingest(t, h, proto.RagIngest{Project: "p", Index: "docs", Path: writeDoc(t, "a.md", "zeppelin sighting\n")})
	waitNoMissing(t, storeOf(t, h, "p/docs"))

	// Hold every ingest embed call; queue more jobs than runners.
	hold.Store(true)
	for i := range 4 {
		if _, err := h.Ingest(proto.RagIngest{Project: "p", Index: "docs",
			Path: writeDoc(t, fmt.Sprintf("b%d.md", i), fmt.Sprintf("harbor note %d\n", i))}); err != nil {
			t.Fatal(err)
		}
	}
	// Wait until the embed model's admission is full and every admitted call
	// is held by the model: the channel's own count, not a quiet interval.
	// The wait used to be "held stopped growing for 300ms", which a late
	// request could break (i_1m8a2s3394vz0513xc8knq, 2026-12-07).
	full := func() bool {
		for _, c := range h.models.Channels.Stats() {
			if c.Model == "nomic-embed-text" {
				return c.InFlight > 0 && c.InFlight >= c.Width && int(held.Load()) == c.InFlight
			}
		}
		return false
	}
	if !testwait.Eventually(t, full) {
		t.Fatalf("ingest admission never filled with held calls: held %d, channels %+v", held.Load(), h.models.Channels.Stats())
	}
	// The admission is full: an ingest-path embed call waits for a slot and
	// never reaches the model.
	before := held.Load()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond) // testlint:timer a window: the probe must fail while admission is full
	_, err := h.embed.EmbedDocs(ctx, []string{"probe"})
	cancel()
	if err == nil || held.Load() != before {
		t.Fatalf("ingest admission not full: probe err %v, held %d → %d", err, before, held.Load())
	}

	ctx, cancel = context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	start := time.Now()
	got, err := h.Search(ctx, proto.RagSearch{Project: "p", Index: "docs", Query: "zeppelin"})
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != "hybrid" || len(got.Hits) == 0 { // a search that waited on admission ends at the test's deadline
		t.Fatalf("search with ingest admission full: mode %s, note %q, %d hits, %v; want hybrid with hits",
			got.Mode, got.Note, len(got.Hits), took)
	}
	free()
}
