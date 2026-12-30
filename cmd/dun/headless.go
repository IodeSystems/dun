package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// `dun -p` (docs/notes/coordinators-and-asks.md "A'", increment 1): the
// engine's loop (runProgrammatic) runs in this process, and its events go
// to one printer, not to stdout as JSON. The printer is the run's only
// writer of the answer and the work, and its only reader of an ask's
// answer; it reads proto events, so a run through dund feeds it the same
// events (increment 3, headless_dund.go).

// bareQuietJobEnd is how long every remaining job must stay quiet before a
// one-shot run ends: a job that has printed nothing for this long is treated
// as one that will never print, and the run returns its answer instead of
// blocking until the outer --timeout.
var bareQuietJobEnd = 30 * time.Second

// firstTurn is the task a run starts with: `-p`'s, or `--engine`'s
// command-line task. Images only from `-p --media`; ready, -p's, runs once
// the servers are up, before the turn (headlessStart).
type firstTurn struct {
	task   string
	images []proto.Image
	ready  func()
}

// headlessStart says on stderr what the run has, before its task: the
// tools, the servers not running, the task. With images the model cannot
// read, the run stops here.
func headlessStart(h *harness.Harness, task string, imgs []proto.Image, noTools bool) {
	headlessTools(os.Stderr, h.ToolNames(), enginecmd.ServersProto(h.Servers()), noTools)
	fmt.Fprintf(os.Stderr, "\ntask: %s\n\n", task)
	if why := h.ImagesRefused(); len(imgs) > 0 && why != "" {
		fatal(errors.New(why))
	}
}

// headlessTools says the tools and the servers not running: a standalone
// run's from its harness, one through dund's from the engine's ready.
func headlessTools(w io.Writer, tools []string, servers []proto.ServerState, noTools bool) {
	if noTools {
		fmt.Fprintln(w, "dun: no tools (--no-tools): a plain chat")
	} else {
		fmt.Fprintf(w, "dun: %d tools ready: %s\n", len(tools), strings.Join(tools, ", "))
	}
	// Name what is NOT running. A one-shot run has no /rag to type, so point at
	// the flags instead of the commands.
	for _, st := range servers {
		switch {
		case st.Running:
		case st.Missing:
			fmt.Fprintf(w, "dun: %s off: %s\n", st.ID, textfmt.OneLine(st.Err))
		case st.Err != "":
			fmt.Fprintf(w, "dun: %s did not start: %s\n", st.ID, textfmt.OneLine(st.Err))
		default:
			fmt.Fprintf(w, "dun: %s off (--%s to start it this run)\n", st.ID, flagOf(st.ID))
		}
	}
}

// headlessPrinter writes a `-p` run's events: the work (tokens, tool
// calls, notices) on stderr, the answer on stdout at the end. It reads an
// ask's answer from stdin and hands it to the engine's input (answerTo).
type headlessPrinter struct {
	mu     sync.Mutex // the writes: an ask is answered off the event path
	answer bool       // answer mode: the tokens are the work; finish prints the answer
	out    io.Writer  // stdout
	errw   io.Writer  // stderr
	stdin  *bufio.Reader
	// answerTo takes an ask's answer: the engine's input (inputStream.answer).
	answerTo func(proto.Answer)

	users  int    // user turns begun
	ended  bool   // the first user turn ended
	failed string // why the first user turn failed: the run exits 1
	total  int    // the last usage event's token total
	reply  string // the last reply: the first turn's, or a later non-empty one
}

func newHeadlessPrinter(answer bool, answerTo func(proto.Answer)) *headlessPrinter {
	return &headlessPrinter{answer: answer, out: os.Stdout, errw: os.Stderr,
		stdin: bufio.NewReader(os.Stdin), answerTo: answerTo}
}

// work is where the streamed text goes: stderr in answer mode, else stdout.
func (p *headlessPrinter) work(s string) {
	if p.answer {
		fmt.Fprint(p.errw, safeErr(s))
	} else {
		fmt.Fprint(p.out, safeOut(s))
	}
}

// over: the run's first user turn ended.
func (p *headlessPrinter) over() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ended
}

// first reports whether the event belongs to the run's first user turn.
func (p *headlessPrinter) first() bool { return p.users == 1 && !p.ended }

// see prints one event. The emitter calls it in order, under its lock: it
// never emits, and never waits on stdin (ask reads on its own goroutine).
func (p *headlessPrinter) see(ev proto.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.errw
	clip := func(s string) string { return safeErr(textfmt.Clip(textfmt.OneLine(s), 200)) }
	switch x := ev.Payload.(type) {
	case *proto.Token:
		p.work(x.Text)
	case *proto.Turn:
		switch x.Kind {
		case "user":
			p.users++
		case "continue":
			fmt.Fprintf(e, "\n--- background job finished; continuing ---\n")
		}
	case *proto.ToolResult:
		if x.Ran != "" { // a call its tool reported: as it ran (dun's name, its args)
			fmt.Fprintf(e, "\n  ⚙ %s → %s\n", safeErr(x.Ran), clip(x.Result))
		}
	case *proto.Notification:
		switch x.Kind {
		case "":
			fmt.Fprintf(e, "\n  🔔 %s\n", clip(x.Text))
		case "docs":
			fmt.Fprintf(e, "\n  🔎 %d relevant doc(s) · %d surfaced\n", x.Found, x.Surfaced)
			for _, d := range x.Docs {
				fmt.Fprintf(e, "     %s  (%s)\n       %s\n", safeErr(d.Title), safeErr(d.Why), safeErr(d.Source))
			}
		case "media":
			fmt.Fprintf(e, "\n  ▣ %s\n", x.Text)
		case "skill":
			fmt.Fprintf(e, "\n  ◆ %s\n", safeErr(x.Text))
		case "budget":
			fmt.Fprintf(e, "\ndun: %s\n", x.Text)
		}
	case *proto.McpLogin:
		if x.Phase == proto.LoginStarted {
			fmt.Fprintf(e, "\n  🔑 %s\n", enginecmd.LoginLine(x.Server, x.URL))
		}
	case *proto.ControlEvent:
		switch {
		case x.ID == "remember" && x.Action == "trigger":
			fmt.Fprintf(e, "\n  🧠 %s\n", clip(x.Message))
		case x.ID == "rules" && x.Action == "offer":
			fmt.Fprintf(e, "\n  %s\n", safeErr(x.Message))
		}
	case *proto.Retry:
		fmt.Fprintf(e, "\n  %s %s\n", retryKindGlyph(x.Kind), x.Text)
	case *proto.Compaction:
		fmt.Fprintf(e, "\n  🗜 %s\n", x.Text)
	case *proto.Ask:
		p.ask(x)
	case *proto.Message:
		if x.Role == "assistant" && (p.first() || strings.TrimSpace(x.Content) != "") {
			p.reply = x.Content
		}
	case *proto.Usage:
		p.total = x.Total
	case *proto.ImageRefused:
		if p.first() {
			p.failed = x.Message
		}
	case *proto.Error:
		if x.End != "" && p.first() {
			p.ended, p.failed = true, x.Error
		}
	case *proto.Done:
		if !p.first() {
			break
		}
		p.ended = true
		switch {
		case p.failed != "": // an image refused: its done follows
		case x.Reason == "interrupted":
			p.failed = harness.ErrInterrupted.Error()
		case x.Reason == "":
			fmt.Fprint(e, numfmt.Commaf("\n\n--- done (%d tokens) ---\n", p.total))
		}
	case *proto.Exit:
		if x.Reason == "jobs quiet" {
			fmt.Fprintf(e, "\n--- all jobs quiet; ending one-shot run ---\n")
		}
	}
}

// retryKindGlyph marks a retry note's state (retryGlyph's, by its kind).
func retryKindGlyph(kind string) string { return retryGlyph(harness.RetryNote{Kind: kind}) }

// finish ends the run's output: why its first turn failed (the run exits
// 1), or "" and the answer printed on stdout.
func (p *headlessPrinter) finish() (failed string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failed != "" {
		return p.failed
	}
	if p.answer {
		fmt.Fprintln(p.out, safeOut(answerOf(p.reply)))
	}
	return ""
}

// ask prompts on stderr and reads the answer from stdin, off the event
// path: a number picks an option; with multi, comma-separated numbers
// (e.g. "1,3") pick several. A closed question (no_custom) takes only an
// option: other text is asked again. At the end of stdin the answer is
// what was read.
func (p *headlessPrinter) ask(a *proto.Ask) {
	e := p.errw
	fmt.Fprintf(e, "\n❓ %s\n", safeErr(a.Question))
	rec := a.RecommendedAll
	if len(rec) == 0 && a.Recommended != "" {
		rec = []string{a.Recommended}
	}
	for i, o := range a.Options {
		mark := ""
		if slices.Contains(rec, o) {
			mark = "  (recommended)"
		}
		fmt.Fprintf(e, "   %d) %s%s\n", i+1, safeErr(o), mark)
	}
	prompt := "answer: "
	if a.Multi && len(a.Options) > 0 {
		prompt = "answer (comma-separated numbers for several): "
	} else if a.NoCustom {
		prompt = "answer (number only): "
	}
	fmt.Fprint(e, prompt)
	go func() {
		for {
			line, err := p.stdin.ReadString('\n')
			v, ok := pickAnswer(strings.TrimSpace(line), a.Options, a.Multi, a.NoCustom)
			if ok || err != nil {
				p.answerTo(proto.Answer{Value: v, AskID: a.AskID})
				return
			}
			p.mu.Lock()
			fmt.Fprintf(e, "answer must be one of the %d options (a number 1–%d): ", len(a.Options), len(a.Options))
			p.mu.Unlock()
		}
	}()
}

// pickAnswer reads a typed line as an answer to a question with options:
// a number is its option; with multi, numbers split by commas or spaces
// are those options, joined. ok false: a closed question (noCustom) got
// something else.
func pickAnswer(line string, options []string, multi, noCustom bool) (string, bool) {
	if multi && len(options) > 0 && strings.ContainsAny(line, ", ") {
		var picked []string
		for _, f := range strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ' ' }) {
			if n, err := strconv.Atoi(f); err == nil && n >= 1 && n <= len(options) {
				picked = append(picked, options[n-1])
			}
		}
		if len(picked) > 0 {
			return strings.Join(picked, ", "), true
		}
	}
	if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= len(options) {
		return options[n-1], true
	}
	return line, !noCustom
}
