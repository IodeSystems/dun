package plansvc

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/planfile"
)

// The four kinds, inferred from what is given; the old words (answer,
// text) still read, as choose and a plain clarify.
func TestBuildAsk_FourKinds(t *testing.T) {
	ws := t.TempDir()
	roots := AskRoots(ws)
	opts := AskOpts{Options: []string{"A", "B"}, Recommend: "A"}
	for _, c := range []struct {
		o    AskOpts
		kind string
	}{
		{opts, AskChoose},
		{AskOpts{Options: opts.Options, Recommend: "A", Kind: "answer"}, AskChoose},
		{AskOpts{}, AskClarify},
		{AskOpts{Kind: "text"}, AskClarify},
		{AskOpts{Kind: "clarify", Readings: []planfile.Reading{{Label: "a", Does: "x"}, {Label: "b", Does: "y"}}, Recommend: "a", Decides: "you: it is yours"}, AskClarify},
	} {
		a, err := BuildAsk(c.o, "q?", ws, roots)
		if err != nil || a.Kind != c.kind {
			t.Fatalf("%+v: %q %v", c.o, a.Kind, err)
		}
	}
	if _, err := BuildAsk(AskOpts{Options: opts.Options, Recommend: "A", Picks: []string{"a.png", "b.png"}}, "q?", ws, roots); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("options and images: %v", err)
	}
	if _, err := BuildAsk(AskOpts{Kind: "clarify", Decides: "you: mine"}, "q?", ws, roots); err == nil || !strings.Contains(err.Error(), "readings") {
		t.Fatalf("a clarify that says whose call it is needs readings: %v", err)
	}
	if _, err := BuildAsk(AskOpts{Kind: "outbox"}, "q?", ws, roots); err == nil {
		t.Fatal("an outbox item is a step's outbox: field")
	}
}
