package plansvc

import (
	"encoding/json"
	"strings"

	"github.com/iodesystems/dun/proto"
)

// Owner first (docs/notes/coordinators-and-asks.md, increment 4; Carl
// 2026-12-28: "the parent should effectively have full control, so if the
// child needs something, it asks the parent"). An agent launched by an
// agent sends its questions (dunctl ask, a plan file's ask:) and proposals
// (dunctl propose) to its launcher first. Two kinds:
//
//   - an in-process sub-agent tells its parent session (harness
//     parentfirst.go), which answers with dunctl msg <child>;
//   - a session-spawned plan owner's ask is a Rec in the one ask store
//     with To its spawner (dund planAsk, from the registry's SpawnedBy).
//     Its notice names the ask's id (AskNotice); only To answers it, by
//     that id (dunctl answer), or forwards it up, which changes To.
//
// The launcher answers, refuses, sends it back to revise, or forwards it.
// It never approves an irreversible act: the person does (AGENTS.md
// "Approvals are the person's").

// ParentAsk is the notice the launcher gets for child who's question q:
// answer is the command that answers it ("dunctl msg 20261228-101010.2",
// "dunctl answer pa7"), forward the sentence that says how to hand it up.
func ParentAsk(who, q, answer, forward string) string {
	return who + " asks: " + q + "\nAnswer it: " + answer + " \"…\". " + forward
}

// ParentPropose is the notice the launcher gets for child who's proposal
// o; answer and forward as ParentAsk's.
func ParentPropose(who string, o ProposeOpts, answer, forward string) string {
	var b strings.Builder
	b.WriteString(who + " proposes: " + strings.TrimSpace(o.Use) + "\nArtifacts: " + ArtifactsLine(o.Artifacts))
	for _, l := range []struct{ k, v string }{{"TL;DR", o.TLDR}, {"Why", o.Why}, {"Risks", o.Risks}} {
		if v := strings.TrimSpace(l.v); v != "" {
			b.WriteString("\n" + l.k + ": " + v)
		}
	}
	b.WriteString("\nYou cannot approve it: only the person approves an irreversible act. " + forward +
		" Or send it back to revise, or refuse it: " + answer + " \"…\".")
	return b.String()
}

// ChildForward is a sub-agent's launcher's way up: its own ask or
// proposal to the person, saying whose it is.
func ChildForward(who string, o *ProposeOpts) string {
	if o == nil {
		return "Or forward it to the person with your own dunctl ask, saying it is " + who + "'s question, and pass their answer on."
	}
	art, _ := json.Marshal(o.Artifacts)
	return "Forward it to the person: dunctl propose --artifacts '" + string(art) + "' --use \"…\" (say it is " + who + "'s), " +
		"then send " + who + " the proposal's id."
}

// ParentProposed is the child's answer when its proposal went to its
// launcher (to: who that is). One wording for both kinds, as the owner's
// prompt says: block what needs it and go on.
func ParentProposed(to string) string {
	return "Sent to " + to + ", not to the person: it forwards the proposal, sends it back, or refuses it. " +
		"Block the steps that need it and go on with the rest: the answer arrives as a message. " +
		"Use the artifacts only once dunctl propose --status <id> says approved: only the person approves."
}

// AskNotice is the notice the session an ask waits on (r.To) gets: the
// ask in plain words, naming its id, and how to answer or forward it. who
// is the asking session ("session <id>", or its name).
func AskNotice(r proto.StepAsk, who string) Notice {
	answer := "dunctl answer " + r.ID
	forward := "Or forward it up, unanswered: dunctl answer " + r.ID + " --forward \"<why>\"."
	var text string
	if len(r.Artifacts) > 0 {
		text = ParentPropose(who, ProposeOpts{Artifacts: r.Artifacts, Use: r.Use, Why: r.Why}, answer+" --reject", forward)
	} else {
		text = ParentAsk(who, stepQuestion(r), answer+askFlag(r), forward)
	}
	if r.ToWhy != "" {
		text = r.ToWhy + ".\n" + text
	}
	return Notice{Plan: r.Session, Event: "ask:" + r.ID, By: who, Body: []string{text}, Wake: true}
}

// askFlag is how an answer to r is typed: an approve ask's --approve, or
// --reject with what is missing; a choice's --choice; else the words.
func askFlag(r proto.StepAsk) string {
	switch {
	case r.Kind == proto.AskApprove:
		return " --approve (done), or --reject"
	case len(r.Options) > 0:
		return " --choice <option>, or --note"
	}
	return " --note"
}

// stepQuestion is r's question as the launcher reads it: its step, its
// options and the recommended one, its document, its why.
func stepQuestion(r proto.StepAsk) string {
	q := strings.TrimSpace(r.Question)
	if r.Step != "" {
		q = "step " + r.Step + ": " + q
	}
	if len(r.Options) > 0 {
		labels := make([]string, len(r.Options))
		for i, o := range r.Options {
			labels[i] = o.Label
			if o.Detail != "" {
				labels[i] += " (" + o.Detail + ")"
			}
		}
		q += "\nOptions: " + strings.Join(labels, " | ")
		if r.Recommend != "" {
			q += "\nRecommended: " + r.Recommend
		}
	}
	if r.Doc != "" {
		q += "\nDocument: " + r.Doc
	}
	if w := strings.TrimSpace(r.Why); w != "" {
		q += "\nWhy: " + w
	}
	return q
}
