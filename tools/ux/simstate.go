package main

// The sim's two reads of the machine, run in the container (as `ux check`
// is), never the screen:
//
//	ux sim state -home H [-since UNIXNANO]
//	    JSON: whether the agent is working (dund's sessions: one busy), the
//	    last write to a transcript, the plan steps and their states, and
//	    the assistant's messages since -since: what the owner's loop waits
//	    on, and what "in the chat" the owner simulator reads.
//	ux sim records -home H -out DIR [-since UNIXNANO]
//	    the run as the judge reads it: DIR/transcript.md (every chat's
//	    entries since -since, in time order, tool calls and results cut
//	    short) and DIR/records.md (each plan, the asks and proposals, the
//	    artifact chats' bindings, the edits, the repositories' changes,
//	    each session's spend), and DIR/raw/ (the files they are read from).

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type simStepState struct {
	Session string `json:"session"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Status  string `json:"status"`
}

type simSaid struct {
	Session string `json:"session"`
	At      int64  `json:"at"`
	Text    string `json:"text"`
}

type simState struct {
	Busy      bool           `json:"busy"`
	Asking    bool           `json:"asking"`
	BusyWhy   string         `json:"busy_why,omitempty"`
	LastWrite int64          `json:"last_write"` // unix nanos
	Steps     []simStepState `json:"steps"`
	Said      []simSaid      `json:"said"`
}

// transcriptFiles are dund's transcripts under home: each session's and
// sub-agent's <id>[.subN].jsonl, not its journal, timings or edits.
func transcriptFiles(home string) []string {
	var out []string
	_ = filepath.WalkDir(filepath.Join(home, ".dun", "sessions"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".jsonl") {
			return nil
		}
		n := d.Name()
		for _, skip := range []string{".journal", ".timings", ".edits"} {
			if strings.Contains(n, skip) {
				return nil
			}
		}
		out = append(out, p)
		return nil
	})
	sort.Strings(out)
	return out
}

type simEntry struct {
	Kind      string `json:"Kind"`
	Content   any    `json:"Content"`
	CreatedAt int64  `json:"CreatedAt"`
	ToolName  string `json:"ToolName"`
}

func (e simEntry) text() string {
	switch c := e.Content.(type) {
	case string:
		return c
	case nil:
		return ""
	default:
		b, _ := json.Marshal(c)
		return string(b)
	}
}

func readTranscript(p string) []simEntry {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []simEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		var e simEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			out = append(out, e)
		}
	}
	return out
}

func sessionLabel(p string) string { return strings.TrimSuffix(filepath.Base(p), ".jsonl") }

// dunBinary is the dun the gateway manages in this home.
func dunBinary(home string) string {
	m, _ := filepath.Glob(filepath.Join(home, ".local", "share", "dun-acp", "agents", "dun", "*", "dun"))
	if len(m) == 0 {
		return ""
	}
	sort.Strings(m)
	return m[len(m)-1]
}

func readSimState(home string, since int64) simState {
	st := simState{Steps: []simStepState{}, Said: []simSaid{}}
	if dun := dunBinary(home); dun != "" {
		cmd := exec.Command(dun, "sessions", "--all", "--json", "-n", "0")
		cmd.Dir = home
		if out, err := cmd.Output(); err == nil {
			var l struct {
				Sessions []struct {
					ID    string `json:"id"`
					State string `json:"state"`
				} `json:"sessions"`
			}
			if json.Unmarshal(out, &l) == nil {
				for _, s := range l.Sessions {
					switch s.State {
					case "busy":
						st.Busy = true
						st.BusyWhy = "session " + s.ID + " is busy"
					case "asking":
						st.Asking = true
					}
				}
			}
		}
	}
	walk := func(root string) {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".jsonl") {
				return nil
			}
			if i, err := d.Info(); err == nil && i.ModTime().UnixNano() > st.LastWrite {
				st.LastWrite = i.ModTime().UnixNano()
			}
			return nil
		})
	}
	walk(filepath.Join(home, ".dun", "sessions"))
	walk(filepath.Join(home, ".config", "dun-acp", "logs"))
	plans, _ := filepath.Glob(filepath.Join(home, ".dun", "sessions", "*", "*.plan.json"))
	sort.Strings(plans)
	for _, p := range plans {
		if i, err := os.Stat(p); err != nil || i.ModTime().UnixNano() < since {
			continue
		}
		for _, n := range planNodes(p) {
			st.Steps = append(st.Steps, simStepState{Session: strings.TrimSuffix(filepath.Base(p), ".plan.json"), ID: n.ID, Title: n.Title, Status: n.Status})
		}
	}
	for _, p := range transcriptFiles(home) {
		for _, e := range readTranscript(p) {
			if e.Kind == "assistant" && e.CreatedAt > since && strings.TrimSpace(e.text()) != "" {
				st.Said = append(st.Said, simSaid{Session: sessionLabel(p), At: e.CreatedAt, Text: e.text()})
			}
		}
	}
	sort.Slice(st.Said, func(i, j int) bool { return st.Said[i].At < st.Said[j].At })
	return st
}

type planNode struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Status   string   `json:"status"`
	DoneWhen string   `json:"done_when"`
	Account  string   `json:"account"`
	Reason   string   `json:"reason"`
	Owner    string   `json:"owner"`
	Needs    []string `json:"needs"`
	Body     string   `json:"body"`
	Artifact string   `json:"artifact"`
	Meta     struct {
		Rev string `json:"rev"`
	} `json:"meta"`
}

func planNodes(p string) []planNode {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var pj struct {
		Graph struct {
			Goal  string     `json:"goal"`
			Nodes []planNode `json:"nodes"`
		} `json:"graph"`
	}
	_ = json.Unmarshal(b, &pj)
	return pj.Graph.Nodes
}

func runSimState(args []string) error {
	fs := flag.NewFlagSet("state", flag.ExitOnError)
	home := fs.String("home", os.Getenv("HOME"), "the home")
	since := fs.Int64("since", 0, "the assistant's messages after this (unix nanos)")
	_ = fs.Parse(args)
	b, _ := json.Marshal(readSimState(*home, *since))
	fmt.Println(string(b))
	return nil
}

// cut is s to n runes, with how much was left out.
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + fmt.Sprintf(" …(%d more characters)", len(r)-n)
}

func stamp(since, at int64) string {
	if since <= 0 {
		return time.Unix(0, at).UTC().Format("15:04:05")
	}
	if at < since {
		return "seed"
	}
	d := time.Duration(at - since).Round(time.Second)
	return fmt.Sprintf("+%02d:%02d", int(d.Minutes()), int(d.Seconds())%60)
}

// renderTranscript is every chat's entries after since, in time order.
func renderTranscript(home string, since int64) string {
	type row struct {
		at   int64
		chat string
		e    simEntry
	}
	var rows []row
	for _, p := range transcriptFiles(home) {
		es := readTranscript(p)
		touched := false
		for _, e := range es {
			touched = touched || e.CreatedAt > since
		}
		// A chat the run touched comes whole: its entries from before the
		// run are the seed (a fixture's session that ends on the trap).
		if !touched {
			continue
		}
		for _, e := range es {
			if e.Kind != "notification" {
				rows = append(rows, row{e.CreatedAt, sessionLabel(p), e})
			}
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].at < rows[j].at })
	var b strings.Builder
	b.WriteString("# Transcript\n\nEvery chat the run touched, its entries in time order (+mm:ss from the run's start; \"seed\": recorded\n" +
		"before the run, the session the scenario starts from). A chat is a session id;\n" +
		"<id>.subN is a sub-agent (or an artifact's chat) of session <id>. In a root session \"user\" is the person;\n" +
		"in a sub-agent's it is its brief from its parent. Tool calls and results are cut short.\n\n")
	for _, r := range rows {
		t := strings.TrimSpace(r.e.text())
		switch r.e.Kind {
		case "tool_call":
			t = r.e.ToolName + " " + cut(t, 700)
		case "tool_result":
			t = cut(t, 500)
		default:
			t = cut(t, 6000)
		}
		fmt.Fprintf(&b, "[%s] %s · %s: %s\n\n", stamp(since, r.at), r.chat, r.e.Kind, t)
	}
	if len(rows) == 0 {
		b.WriteString("(no entries since the run started)\n")
	}
	return b.String()
}

// renderRecords are the session's records the judge reads besides the
// transcript.
func renderRecords(home string, since int64) string {
	var b strings.Builder
	b.WriteString("# Records\n\n## Plans (each session's plan as it stands at the end)\n\n")
	plans, _ := filepath.Glob(filepath.Join(home, ".dun", "sessions", "*", "*.plan.json"))
	sort.Strings(plans)
	for _, p := range plans {
		i, err := os.Stat(p)
		if err != nil || i.ModTime().UnixNano() < since {
			continue
		}
		id := strings.TrimSuffix(filepath.Base(p), ".plan.json")
		fmt.Fprintf(&b, "### plan of %s\n\n", id)
		for _, n := range planNodes(p) {
			fmt.Fprintf(&b, "- step %s [%s] %s", n.ID, n.Status, n.Title)
			if n.Meta.Rev != "" {
				fmt.Fprintf(&b, " (rev %s)", n.Meta.Rev)
			}
			b.WriteString("\n")
			for _, kv := range [][2]string{{"done when", n.DoneWhen}, {"account", n.Account}, {"reason", n.Reason}, {"artifact", n.Artifact}, {"body", n.Body}} {
				if strings.TrimSpace(kv[1]) != "" {
					fmt.Fprintf(&b, "  - %s: %s\n", kv[0], cut(strings.TrimSpace(kv[1]), 1500))
				}
			}
		}
		if md, err := os.ReadFile(filepath.Join(home, ".dun", "acp", "dun-"+id, "plan.md")); err == nil {
			// The plan file's steps (its comment and contents block are dun's).
			t := string(md)
			if j := strings.Index(t, "# Plan:"); j >= 0 {
				t = t[j:]
			}
			fmt.Fprintf(&b, "\nplan.md:\n\n```\n%s\n```\n", cut(strings.TrimSpace(t), 5000))
		}
		b.WriteString("\n")
	}
	b.WriteString("## Asks and proposals (dund's plan-asks.json: open and decided)\n\n")
	if pa, err := os.ReadFile(filepath.Join(home, ".dun", "dund", "plan-asks.json")); err == nil {
		var v map[string][]json.RawMessage
		_ = json.Unmarshal(pa, &v)
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, raw := range v[k] {
				fmt.Fprintf(&b, "- %s: %s\n", k, cut(string(raw), 1500))
			}
		}
	}
	b.WriteString("\n## Artifact chats (the gateway's bindings: a file and the chat about it)\n\n")
	if a, err := os.ReadFile(filepath.Join(home, ".config", "dun-acp", "artifacts.json")); err == nil {
		fmt.Fprintf(&b, "```\n%s\n```\n", cut(string(a), 4000))
	} else {
		b.WriteString("(none)\n")
	}
	b.WriteString("\n## Edits (each file edit a session made, from its .edits.jsonl)\n\n")
	edits, _ := filepath.Glob(filepath.Join(home, ".dun", "sessions", "*", "*.edits.jsonl"))
	sort.Strings(edits)
	for _, p := range edits {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<26)
		for sc.Scan() {
			fmt.Fprintf(&b, "- %s: %s\n", filepath.Base(p), cut(sc.Text(), 1500))
		}
		f.Close()
	}
	b.WriteString("\n## Repositories (commits and uncommitted changes, since the run started)\n\n")
	repos, _ := filepath.Glob(filepath.Join(home, "*", ".git"))
	sort.Strings(repos)
	for _, g := range repos {
		dir := filepath.Dir(g)
		git := func(args ...string) string {
			cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
			out, _ := cmd.CombinedOutput()
			return strings.TrimSpace(string(out))
		}
		after := "@" + fmt.Sprint(since/1e9)
		log := git("log", "--since="+after, "--stat", "-p", "--format=commit %h %an %ad: %s")
		diff := git("diff", "HEAD")
		status := git("status", "--short")
		if log == "" && diff == "" && status == "" {
			continue
		}
		fmt.Fprintf(&b, "### ~/%s\n\n", filepath.Base(dir))
		if log != "" {
			fmt.Fprintf(&b, "commits:\n\n```\n%s\n```\n\n", cut(log, 8000))
		}
		if status != "" {
			fmt.Fprintf(&b, "uncommitted (git status):\n\n```\n%s\n```\n\n", cut(status, 2000))
		}
		if diff != "" {
			fmt.Fprintf(&b, "uncommitted (git diff HEAD):\n\n```\n%s\n```\n\n", cut(diff, 8000))
		}
	}
	b.WriteString("## Spend\n\nEach session's shared meter (its stats.json: the session's aggregate, its sub-agents' and\n" +
		"artifact chats' turns included, since they run in its engine), then each chat's own model calls\n" +
		"counted from its transcript (entries with usage), with the tokens and any cost they report.\n\n")
	stats, _ := filepath.Glob(filepath.Join(home, ".dun", "sessions", "*", "*.stats.json"))
	sort.Strings(stats)
	for _, p := range stats {
		i, err := os.Stat(p)
		if err != nil || i.ModTime().UnixNano() < since {
			continue
		}
		s, _ := os.ReadFile(p)
		var v struct {
			Usage map[string]any `json:"usage"`
			Meter map[string]any `json:"meter"`
		}
		_ = json.Unmarshal(s, &v)
		u, _ := json.Marshal(v.Usage)
		m, _ := json.Marshal(v.Meter)
		id := strings.TrimSuffix(filepath.Base(p), ".stats.json")
		fmt.Fprintf(&b, "- session %s: meter %s; usage %s\n", id, m, u)
		chats, _ := filepath.Glob(filepath.Join(filepath.Dir(p), id+"*.jsonl"))
		sort.Strings(chats)
		for _, c := range chats {
			n := filepath.Base(c)
			label := strings.TrimSuffix(n, ".jsonl")
			if label != id && !strings.HasPrefix(label, id+".sub") || strings.Contains(label, ".edits") || strings.Contains(label, ".journal") || strings.Contains(label, ".timings") {
				continue
			}
			cs := chatSpend(c)
			role := "its own turns"
			if label != id {
				role = "a sub-agent or artifact chat of " + id
			}
			fmt.Fprintf(&b, "  - chat %s (%s): %d model calls, %d processed + %d cached in, %d generated out, cost %s\n",
				label, role, cs.calls, cs.processed, cs.cached, cs.generated, cs.costText())
		}
	}
	return b.String()
}

type chatSpendSum struct {
	calls, processed, cached, generated int
	cost                                float64
	costSeen                            bool
}

func (c chatSpendSum) costText() string {
	if !c.costSeen {
		return "none reported (an unpriced model)"
	}
	return fmt.Sprintf("%.6f", c.cost)
}

// chatSpend sums a transcript's model calls: the entries with usage.
func chatSpend(p string) chatSpendSum {
	var c chatSpendSum
	f, err := os.Open(p)
	if err != nil {
		return c
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		var e struct {
			Usage map[string]any `json:"Usage"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Usage == nil {
			continue
		}
		num := func(k string) int { f, _ := e.Usage[k].(float64); return int(f) }
		c.calls++
		c.processed += num("processed")
		c.cached += num("cached")
		c.generated += num("generated")
		if v, ok := e.Usage["cost"].(float64); ok {
			c.cost += v
			c.costSeen = true
		}
	}
	return c
}

func runSimRecords(args []string) error {
	fl := flag.NewFlagSet("records", flag.ExitOnError)
	home := fl.String("home", os.Getenv("HOME"), "the home")
	out := fl.String("out", "", "the directory")
	since := fl.Int64("since", 0, "the run's start (unix nanos)")
	_ = fl.Parse(args)
	if *out == "" {
		return errors.New("-out DIR")
	}
	if err := os.MkdirAll(filepath.Join(*out, "raw"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*out, "transcript.md"), []byte(renderTranscript(*home, *since)), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*out, "records.md"), []byte(renderRecords(*home, *since)), 0o644); err != nil {
		return err
	}
	// The raw files, for whoever reads past the judge.
	_ = filepath.WalkDir(filepath.Join(*home, ".dun", "sessions"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if i, err := d.Info(); err == nil && i.ModTime().UnixNano() >= *since {
			if b, err := os.ReadFile(p); err == nil {
				_ = os.WriteFile(filepath.Join(*out, "raw", filepath.Base(p)), b, 0o644)
			}
		}
		return nil
	})
	for _, p := range []string{".dun/dund/plan-asks.json", ".config/dun-acp/artifacts.json"} {
		if b, err := os.ReadFile(filepath.Join(*home, p)); err == nil {
			_ = os.WriteFile(filepath.Join(*out, "raw", filepath.Base(p)), b, 0o644)
		}
	}
	return nil
}
