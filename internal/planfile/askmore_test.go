package planfile

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

const askMorePlan = `# Plan: answer Dana

## 1 [!] Proposal: reply in the thread
done when: the person answers the proposal
reason: waiting on your approval
blocked by: you · propose: text reply; link https://github.com/o/r/pull/12 3f2a9c1; text
use: reply in slack #eng, thread 1712.33, to Dana's "can we archive the old rows?"
why: she asked for a date

Context for the reply.

` + "```text\nYes: cold storage, by Friday.\n```\n\n~~~text\nand a second note\n~~~" + `

## 2 [!] Proposal: open the PR for review
done when: the person answers the proposal
reason: waiting on your approval
blocked by: you · propose: link https://github.com/o/r/pull/12 3f2a9c1
use: mark it ready for review on github o/r · why: the fix is ready

## 3 [!] Which archive
done when: the reading is chosen
reason: ambiguous
blocked by: you · ask: Does archive mean delete or cold storage?
kind: clarify · readings: delete: drops rows after 90 days; cold: moves them to cold storage
recommend: cold · decides: requester: only Dana knows which she meant
in reply to: Dana in #eng
`

// The proposal and clarify fields parse, and each one's parts are read.
func TestAskMore_Parse(t *testing.T) {
	g, probs := Parse(askMorePlan)
	if len(probs) > 0 {
		t.Fatalf("problems: %v", probs)
	}
	n := g.Get("1")
	if !IsProposal(n) || !strings.HasPrefix(Use(n), "reply in slack #eng") || !IsAsk(n) {
		t.Fatalf("text proposal: %+v", n.Meta)
	}
	as, err := Artifacts(n)
	want := []Artifact{{Name: "reply", Text: "Yes: cold storage, by Friday."}, {Link: "https://github.com/o/r/pull/12", Version: "3f2a9c1"}, {Text: "and a second note"}}
	if err != nil || len(as) != 3 || as[0] != want[0] || as[1] != want[1] || as[2] != want[2] {
		t.Fatalf("artifacts: %+v %v", as, err)
	}
	if ProposeLine(want) != Meta(n, MetaPropose) {
		t.Fatalf("line: %q", ProposeLine(want))
	}
	if again := (&taskgraph.Node{Details: ProposeBody(want), Meta: map[string]string{MetaPropose: ProposeLine(want)}}); true {
		if as, err := Artifacts(again); err != nil || len(as) != 3 || as[2] != want[2] {
			t.Fatalf("body round trip: %+v %v", as, err)
		}
	}
	if as, err := Artifacts(g.Get("2")); err != nil || len(as) != 1 || as[0].Version != "3f2a9c1" {
		t.Fatalf("draft: %+v %v", as, err)
	}
	c := g.Get("3")
	rs := Readings(Meta(c, MetaReadings))
	who, why := Decides(Meta(c, MetaDecides))
	if len(rs) != 2 || rs[1] != (Reading{"cold", "moves them to cold storage"}) || who != DecidesRequester || why != "only Dana knows which she meant" {
		t.Fatalf("clarify: %+v %q %q", rs, who, why)
	}
	// The file writes them back, and they parse the same.
	again, probs := Parse(Markdown(g))
	if len(probs) > 0 || ProposalKey(again.Get("1")) != ProposalKey(n) || ProposalKey(again.Get("2")) == "" || Meta(again.Get("3"), MetaDecides) != Meta(c, MetaDecides) {
		t.Fatalf("round trip: %v\n%s", probs, Markdown(g))
	}
	if !strings.Contains(Contents(g, askMorePlan, nil), "you (proposal)") {
		t.Fatalf("contents: %s", Contents(g, askMorePlan, nil))
	}
}

// What a proposal or a clarify lacks is said with its line.
func TestAskMore_Problems(t *testing.T) {
	fence := "```text\nYes: cold storage, by Friday.\n```"
	for _, c := range []struct {
		edit [2]string
		want string
	}{
		{[2]string{fence, ""}, "next fenced block"},
		{[2]string{"blocked by: you · propose: text reply", "blocked by: you · ask: Send? · propose: text reply"}, "its own ask"},
		{[2]string{"propose: link https://github.com/o/r/pull/12 3f2a9c1\n", "propose: link https://github.com/o/r/pull/12\n"}, "a link item is"},
		{[2]string{"propose: link https://github.com/o/r/pull/12 3f2a9c1\n", "propose: link o/r#12 3f2a9c1\n"}, "not a URL"},
		{[2]string{"use: mark it ready for review on github o/r · ", ""}, "needs use:"},
		{[2]string{"blocked by: you · propose: link https://github.com/o/r/pull/12 3f2a9c1\n", "blocked by: you · ask: Ready?\n"}, "is a proposal's"},
		{[2]string{"propose: link https://github.com/o/r/pull/12 3f2a9c1\n", "propose: page https://x\n"}, "each item is"},
		{[2]string{"recommend: cold", "recommend: keep"}, "names none of the readings"},
		{[2]string{"decides: requester: only Dana knows which she meant", "decides: findable: in the docs"}, "do not ask"},
		{[2]string{"decides: requester: only Dana knows which she meant", "decides: Dana"}, "one-line why"},
		{[2]string{"kind: clarify · ", ""}, "add kind: clarify"},
	} {
		text := strings.Replace(askMorePlan, c.edit[0], c.edit[1], 1)
		if text == askMorePlan {
			t.Fatalf("%q: the edit changed nothing", c.edit[0])
		}
		_, probs := Parse(text)
		got := ""
		for _, p := range probs {
			got += Problem(p) + "\n"
		}
		if !strings.Contains(got, c.want) || !strings.HasPrefix(got, "line ") {
			t.Errorf("%q: %q, want %q", c.edit, got, c.want)
		}
	}
}

// The old outbox spelling is not read: its fields are no fields of the
// plan's, and no ask comes of them.
func TestAskMore_NoOutboxSpelling(t *testing.T) {
	g, _ := Parse("# Plan: x\n\n## 1 [!] Reply\ndone when: d\nreason: r\nblocked by: you · outbox: text · to: #eng · why: w\n\n```text\nhi\n```\n")
	if n := g.Get("1"); n == nil || IsAsk(n) {
		t.Fatalf("an outbox: line made an ask: %+v", n)
	}
}

// A text's MIME type is its block's info string: written and read back;
// "text" (a proposal before mime, or by hand) is none, and a proposal
// with no mime keeps the key it had before mime.
func TestAskMore_TextMime(t *testing.T) {
	as := []Artifact{{Name: "PR description", Text: "# PR 12", Mime: "text/markdown"}, {Name: "reply", Text: "Hi"}}
	n := &taskgraph.Node{Details: ProposeBody(as), Meta: map[string]string{MetaPropose: ProposeLine(as)}}
	if !strings.Contains(n.Details, "```text/markdown\n# PR 12\n```") || !strings.Contains(n.Details, "```text\nHi\n```") {
		t.Fatalf("the body: %s", n.Details)
	}
	got, err := Artifacts(n)
	if err != nil || len(got) != 2 || got[0] != as[0] || got[1] != as[1] {
		t.Fatalf("read back: %+v %v", got, err)
	}
	plain := &taskgraph.Node{Details: "~~~text\nHi\n~~~", Meta: map[string]string{MetaPropose: "text reply"}}
	old := strings.Join([]string{"proposal", "", "text reply", "", "Hi"}, "\x00")
	if k := ProposalKey(plain); k != old {
		t.Fatalf("the key of a proposal with no mime: %q, want %q", k, old)
	}
}
