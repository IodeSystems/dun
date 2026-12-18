package plansvc

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

func fullBrief(opts ...string) proto.Brief {
	b := proto.Brief{TLDR: "the cache needs a store", Why: "one writer", Files: []string{"internal/cache/store.go"}}
	for _, o := range opts {
		b.Options = append(b.Options, proto.BriefOption{Label: o, Pros: "p", Cons: "c", Risks: "none"})
	}
	return b
}

// A complete briefing passes; each piece left out is named, as the flag
// or field to add.
func TestCheckBrief_SaysWhatToAdd(t *testing.T) {
	opts := []string{"SQLite", "Postgres"}
	if msg := CheckBrief(opts, false, fullBrief(opts...)); msg != "" {
		t.Fatalf("complete: %s", msg)
	}
	b := fullBrief(opts...)
	b.TLDR, b.Why, b.Files = "", "", nil
	b.Options[1].Cons, b.Options[1].Risks = "", ""
	msg := CheckBrief(opts, false, b)
	for _, want := range []string{"`tldr`", `for option "Postgres": ` + "`cons`, `risks`", "`why`", "`link` or `file`", "ask again"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in %s", want, msg)
		}
	}
	if strings.Contains(msg, `option "SQLite"`) {
		t.Errorf("SQLite is complete: %s", msg)
	}
	b = fullBrief(opts...)
	b.Files, b.Links = nil, []string{"https://github.com/o/r/pull/12"}
	if msg := CheckBrief(opts, false, b); msg != "" {
		t.Fatalf("a link is enough: %s", msg)
	}
}

// Many items are one item: more than five options, a multiple choice over
// more than three, or items that differ only by a number.
func TestCheckBrief_ManyItemsAreOneItem(t *testing.T) {
	for _, c := range []struct {
		name  string
		opts  []string
		multi bool
	}{
		{"six", []string{"a", "b", "c", "d", "e", "f"}, false},
		{"multi four", []string{"a", "b", "c", "d"}, true},
		{"numbered", []string{"PR 12", "PR 13", "PR 14"}, false},
	} {
		msg := CheckBrief(c.opts, c.multi, fullBrief(c.opts...))
		if !strings.Contains(msg, "Triage these N: approve my plan for each?") || !strings.Contains(msg, `"Approve the plan" and "Discuss"`) {
			t.Errorf("%s: %s", c.name, msg)
		}
	}
	for _, ok := range [][]string{{"a", "b", "c", "d", "e"}, {"v1 API", "v2 API"}} {
		if msg := ManyItems(ok, false); msg != "" {
			t.Errorf("%v is a choice: %s", ok, msg)
		}
	}
}

func TestCheckProposalBrief(t *testing.T) {
	if msg := CheckProposalBrief(proto.Brief{TLDR: "t", Risks: "none"}); msg != "" {
		t.Fatal(msg)
	}
	if msg := CheckProposalBrief(proto.Brief{}); !strings.Contains(msg, "`tldr`") || !strings.Contains(msg, "`risks`") {
		t.Fatal(msg)
	}
}
