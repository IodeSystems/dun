package harness

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

// The one choice list (Carl 2026-12-12): what dunctl ask sends fits the
// desk's list, and what comes back is told to the model plainly.

// checkAsk: one recommendation at most, for one answer and for several;
// details no more than the options.
func TestCheckAsk_OneRecommended(t *testing.T) {
	parallel(t)
	opts := []string{"a", "b", "c"}
	for _, c := range []struct {
		name    string
		details []string
		multi   bool
		rec     []string
		want    string
	}{
		{"one", nil, false, []string{"a"}, ""},
		{"one with details", []string{"x", "", "z"}, false, []string{"a"}, ""},
		{"none", nil, false, nil, "the one option you recommend"},
		{"two", nil, false, []string{"a", "b"}, "names 2 options: recommend one"},
		{"multi none", nil, true, nil, ""},
		{"multi one", nil, true, []string{"b"}, ""},
		{"multi two", nil, true, []string{"a", "b"}, "recommend one"},
		{"not an option", nil, false, []string{"d"}, "exactly as written"},
		{"too many details", []string{"1", "2", "3", "4"}, false, []string{"a"}, "more `details` than options"},
	} {
		got := checkAsk("q?", opts, c.details, c.multi, c.rec)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// Details and the skip reach the engine's ask (AskExtra), each detail one
// line; --closed is noCustom.
func TestAsk_DetailsAndClosed(t *testing.T) {
	parallel(t)
	h, got := askHarness(t, "yes")
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Ship it?" --option yes --detail "tests pass;   tag now" --pros p --cons c --risks none --option no --pros p --cons c --risks none --closed --recommend yes --tldr t --why w --file f.go`})
	if out != "yes\n" {
		t.Errorf("output %q", out)
	}
	g := (*got)[0]
	if g.extra.Brief == nil || g.extra.Brief.Why != "w" {
		t.Errorf("brief %+v", g.extra.Brief)
	}
	g.extra.Brief = nil
	if !g.noCustom || !reflect.DeepEqual(g.extra, AskExtra{Details: []string{"tests pass; tag now"}, Skip: true}) {
		t.Errorf("asked %+v", g)
	}
	// The clients' ask_user row has them too.
	args, ok := h.askClient("exec", `{"command":"dunctl ask \"Ship it?\" --option yes --detail \"tag now\" --pros p --cons c --risks none --option no --pros p --cons c --risks none --closed --recommend yes --tldr t --why w --file f.go"}`)
	if !ok || !reflect.DeepEqual(args["details"], []string{"tag now"}) || args["closed"] != true {
		t.Errorf("client args %+v", args)
	}
}

// Words that are none of the options come back marked as the person's own;
// a pick comes back as written.
func TestAsk_OwnWordsMarked(t *testing.T) {
	parallel(t)
	h, _ := askHarness(t, "MySQL, we run it already")
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Which db?" --option Postgres --pros p --cons c --risks none --option SQLite --pros p --cons c --risks none --recommend SQLite --tldr t --why w --file f.go`})
	if out != askOwnWords+"MySQL, we run it already\n" {
		t.Errorf("output %q", out)
	}
}

// A skip (or an empty answer, as an older client sends) is not an answer:
// the model is told to decide itself and say so, and the call succeeds.
func TestAsk_SkipTold(t *testing.T) {
	parallel(t)
	for name, ask := range map[string]AskFunc{
		"skip": func(context.Context, string, []string, bool, bool, []string) (string, error) {
			return "", ErrAskSkipped
		},
		"empty": func(context.Context, string, []string, bool, bool, []string) (string, error) { return "  ", nil },
	} {
		h, _ := harness(t, func(c *Config) { c.NonInteractive = false; c.Ask = ask })
		out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "q?" --option a --pros p --cons c --risks none --option b --pros p --cons c --risks none --recommend a --tldr t --why w --file f.go`})
		if out != askSkippedTold+"\n" {
			t.Errorf("%s: %q", name, out)
		}
		if res, msg := ctlCall(t, h, h.control.token, "ask", briefed(map[string]any{"question": "q?", "options": []string{"a", "b"}, "recommended": []string{"a"}})); msg != "" || res != askSkippedTold {
			t.Errorf("%s over the socket: %q %q", name, res, msg)
		}
	}
}

// One question per call: a second question is refused, before anyone is
// asked, and the help says to ask the next after the answer.
func TestAsk_OneQuestionPerCall(t *testing.T) {
	parallel(t)
	h, got := askHarness(t, "a")
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "First?" "Second?" --option a --pros p --cons c --risks none --option b --pros p --cons c --risks none --recommend a --tldr t --why w --file f.go`})
	if !strings.Contains(out, "too many arguments") || len(*got) != 0 {
		t.Errorf("two questions: %q, asked %+v", out, *got)
	}
	if out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask --help`}); !strings.Contains(out, "One question per call") || !strings.Contains(out, "--detail") {
		t.Errorf("help: %q", out)
	}
}

// A call of the shape before details and --closed is asked as it was: no
// details, free text offered, a skip allowed.
func TestAsk_OldShape(t *testing.T) {
	parallel(t)
	h, got := askHarness(t, "SQLite")
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Which database?" --option Postgres --pros p --cons c --risks none --option SQLite --pros p --cons c --risks none --recommend SQLite --tldr t --why w --file f.go --timeout 5m`})
	if out != "SQLite\n" {
		t.Errorf("output %q", out)
	}
	if g := (*got)[0]; g.noCustom || g.extra.Details != nil || !g.extra.Skip || !reflect.DeepEqual(g.rec, []string{"SQLite"}) {
		t.Errorf("asked %+v", g)
	}
	// Over the socket, params with no details key.
	if res, msg := ctlCall(t, h, h.control.token, "ask", briefed(map[string]any{"question": "q?", "options": []string{"SQLite", "b"}, "recommended": []string{"SQLite"}})); msg != "" || res != "SQLite" {
		t.Errorf("socket: %q %q", res, msg)
	}
}

// History shows a dunctl ask result as the person's row: their words with
// no marker, a skip as "(skipped)".
func TestAskAnswerShown(t *testing.T) {
	parallel(t)
	for in, want := range map[string]string{
		"SQLite\n":                                  "SQLite\n",
		askOwnWords + "MySQL\n":                     "MySQL\n",
		"lint\n" + askOwnWords + "docs\n":           "lint\ndocs\n",
		askSkippedTold + "\n":                       "(skipped)\n",
		"no answer in 5m: " + askSkippedTold + "\n": "(skipped)\n",
	} {
		if got := askAnswerShown(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
