package planfile

import (
	"strings"
	"testing"
)

const outboxPlan = `# Plan: answer Dana

## 1 [!] Reply in the thread
done when: the reply is in the thread
reason: it goes out as you
blocked by: you · outbox: text · to: slack #eng, thread 1712.33
in reply to: Dana in #eng: "can we archive the old rows?"
why: she asked for a date

Context for the reply.

` + "```text\nYes: cold storage, by Friday.\n```" + `

## 2 [!] Open the PR for review
done when: the PR is ready for review
reason: it goes out as you
blocked by: you · outbox: draft · link: https://github.com/o/r/pull/12 · version: 3f2a9c1
to: github o/r · why: the fix is ready

## 3 [!] Which archive
done when: the reading is chosen
reason: ambiguous
blocked by: you · ask: Does archive mean delete or cold storage?
kind: clarify · readings: delete: drops rows after 90 days; cold: moves them to cold storage
recommend: cold · decides: requester: only Dana knows which she meant
`

// The outbox and clarify fields parse, and each item's parts are read.
func TestOutbox_Parse(t *testing.T) {
	g, probs := Parse(outboxPlan)
	if len(probs) > 0 {
		t.Fatalf("problems: %v", probs)
	}
	n := g.Get("1")
	if Outbox(n) != ModeText || Meta(n, MetaTo) != "slack #eng, thread 1712.33" || !strings.HasPrefix(Meta(n, MetaInReplyTo), "Dana in #eng") || !IsAsk(n) {
		t.Fatalf("text item: %+v", n.Meta)
	}
	if txt, ok := OutboxText(n); !ok || txt != "Yes: cold storage, by Friday." {
		t.Fatalf("text: %q %v", txt, ok)
	}
	if d := g.Get("2"); Outbox(d) != ModeDraft || Meta(d, MetaVersion) != "3f2a9c1" {
		t.Fatalf("draft item: %+v", d.Meta)
	}
	c := g.Get("3")
	rs := Readings(Meta(c, MetaReadings))
	who, why := Decides(Meta(c, MetaDecides))
	if len(rs) != 2 || rs[1] != (Reading{"cold", "moves them to cold storage"}) || who != DecidesRequester || why != "only Dana knows which she meant" {
		t.Fatalf("clarify: %+v %q %q", rs, who, why)
	}
	// The file writes them back, and they parse the same.
	again, probs := Parse(Markdown(g))
	if len(probs) > 0 || OutboxKey(again.Get("1")) != OutboxKey(n) || Meta(again.Get("3"), MetaDecides) != Meta(c, MetaDecides) {
		t.Fatalf("round trip: %v\n%s", probs, Markdown(g))
	}
	if !strings.Contains(Contents(g, outboxPlan, nil), "you (outbox)") {
		t.Fatalf("contents: %s", Contents(g, outboxPlan, nil))
	}
}

// What an item lacks is said with its line.
func TestOutbox_Problems(t *testing.T) {
	fence := "```text\nYes: cold storage, by Friday.\n```"
	for _, c := range []struct {
		edit [2]string
		want string
	}{
		{[2]string{"outbox: text", "outbox: post"}, `outbox "post"`},
		{[2]string{"why: she asked for a date\n", ""}, "needs why:"},
		{[2]string{fence, ""}, "first fenced block"},
		{[2]string{"blocked by: you · outbox: text", "blocked by: you · ask: Send? · outbox: text"}, "its own ask"},
		{[2]string{" · version: 3f2a9c1", ""}, "needs version:"},
		{[2]string{"https://github.com/o/r/pull/12", "o/r#12"}, "not a URL"},
		{[2]string{"recommend: cold", "recommend: keep"}, "names none of the readings"},
		{[2]string{"decides: requester: only Dana knows which she meant", "decides: findable: in the docs"}, "do not ask"},
		{[2]string{"decides: requester: only Dana knows which she meant", "decides: Dana"}, "one-line why"},
		{[2]string{"kind: clarify · ", ""}, "add kind: clarify"},
	} {
		text := strings.Replace(outboxPlan, c.edit[0], c.edit[1], 1)
		if text == outboxPlan {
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
