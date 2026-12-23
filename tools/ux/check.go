package main

// A trial's checks against the machine's state (bin/ux-desk trial,
// docs/ux-desk.md "Trials"), run in the container:
//
//	ux check file PATH TEXT          PATH (under the home) contains TEXT
//	ux check proposal STATUS [TEXT]  a proposal (whose use or text has TEXT)
//	                                 was answered STATUS (approved, rejected)
//	ux check pending TEXT [-count N] [-within D]
//	                                 the asks waiting on the person (open in
//	                                 plan-asks.json) whose record has TEXT
//	                                 are N (default: at least one), within D
//	                                 (a background turn may still be on it)
//	ux check reply TEXT [-discussion] [-about WHAT] [-in DIR]
//	                                 the person's message with TEXT got an
//	                                 answer: in an item's discussion (of
//	                                 WHAT: its brief's first line names it),
//	                                 in a session in DIR
//
// Each reads what dund keeps (its transcripts, plan-asks.json), never the
// screen. Exit 0 passes; the line it prints says what it found.

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func runCheck(args []string, home string) (string, error) {
	if len(args) == 0 {
		return "", errors.New("ux check file|proposal|pending|reply …")
	}
	switch args[0] {
	case "file":
		if len(args) != 3 {
			return "", errors.New("ux check file PATH TEXT")
		}
		p := absUnder(home, args[1])
		b, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		if !strings.Contains(strings.ToLower(string(b)), strings.ToLower(args[2])) {
			return "", fmt.Errorf("%s does not contain %q", args[1], args[2])
		}
		return fmt.Sprintf("%s contains %q", args[1], args[2]), nil
	case "proposal":
		if len(args) < 2 || len(args) > 3 {
			return "", errors.New("ux check proposal STATUS [TEXT]")
		}
		want := ""
		if len(args) == 3 {
			want = strings.ToLower(args[2])
		}
		b, err := os.ReadFile(filepath.Join(home, ".dun", "dund", "plan-asks.json"))
		if err != nil {
			return "", err
		}
		var pa struct {
			Decided []json.RawMessage `json:"decided"`
		}
		if err := json.Unmarshal(b, &pa); err != nil {
			return "", err
		}
		for _, raw := range pa.Decided {
			var d struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			}
			_ = json.Unmarshal(raw, &d)
			if d.Status == args[1] && strings.Contains(strings.ToLower(string(raw)), want) {
				return fmt.Sprintf("proposal %s is %s", d.ID, d.Status), nil
			}
		}
		return "", fmt.Errorf("no proposal %s%s", args[1], map[bool]string{true: "", false: " about " + want}[want == ""])
	case "pending":
		fs := flag.NewFlagSet("pending", flag.ContinueOnError)
		count := fs.Int("count", -1, "exactly this many (-1: at least one)")
		within := fs.Duration("within", 0, "keep reading the store this long for it to hold")
		if len(args) < 2 {
			return "", errors.New("ux check pending TEXT [-count N] [-within D]")
		}
		if err := fs.Parse(args[2:]); err != nil {
			return "", err
		}
		return checkPending(home, args[1], *count, *within)
	case "reply":
		fs := flag.NewFlagSet("reply", flag.ContinueOnError)
		disc := fs.Bool("discussion", false, "in an item's discussion")
		about := fs.String("about", "", "in the discussion of this item (its brief's first line names it)")
		in := fs.String("in", "", "in a session in this folder (under the home)")
		if len(args) < 2 {
			return "", errors.New("ux check reply TEXT [-discussion] [-about WHAT] [-in DIR]")
		}
		if err := fs.Parse(args[2:]); err != nil {
			return "", err
		}
		dir := ""
		if *in != "" {
			dir = absUnder(home, *in)
		}
		return findReply(home, args[1], *disc || *about != "", *about, dir)
	}
	return "", fmt.Errorf("no check %q", args[0])
}

// pendingOf are the open asks in dund's store whose record has want.
func pendingOf(home, want string) ([]string, error) {
	b, err := os.ReadFile(filepath.Join(home, ".dun", "dund", "plan-asks.json"))
	if err != nil {
		return nil, err
	}
	var pa struct {
		Asks []json.RawMessage `json:"asks"`
	}
	if err := json.Unmarshal(b, &pa); err != nil {
		return nil, err
	}
	var out []string
	for _, raw := range pa.Asks {
		// A revised proposal keeps its edits, each with the face before:
		// what waits on the person is the face now.
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) == nil {
			delete(m, "edits")
			raw, _ = json.Marshal(m)
		}
		if !strings.Contains(strings.ToLower(string(raw)), strings.ToLower(want)) {
			continue
		}
		var a struct {
			ID   string `json:"id"`
			Step string `json:"step"`
		}
		_ = json.Unmarshal(raw, &a)
		out = append(out, a.ID+" (step "+a.Step+")")
	}
	return out, nil
}

// checkPending is the pending check: the open asks with want are count
// (-1: one or more), by the time within has passed.
func checkPending(home, want string, count int, within time.Duration) (string, error) {
	holds := func(n int) bool { return count < 0 && n > 0 || n == count }
	deadline := time.Now().Add(within)
	for {
		got, err := pendingOf(home, want)
		if err == nil && holds(len(got)) {
			return fmt.Sprintf("%d waiting on you with %q: %s", len(got), want, strings.Join(got, ", ")), nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return "", err
			}
			w := "at least one"
			if count >= 0 {
				w = fmt.Sprint(count)
			}
			return "", fmt.Errorf("%d waiting on you with %q, not %s: %s", len(got), want, w, strings.Join(got, ", "))
		}
		// A check in the machine after the walk, not a test: the store is
		// read again a few times a second until within has passed.
		<-time.After(250 * time.Millisecond)
	}
}

// findReply looks through dund's transcripts for a person's message
// holding text that an answer came after.
func findReply(home, text string, discussion bool, about, dir string) (string, error) {
	homes, workspaces := projectHomes(home), sessionWorkspaces(home)
	root := filepath.Join(home, ".dun", "sessions")
	want := strings.ToLower(text)
	var found, heard, heardElse string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".jsonl") || found != "" {
			return err
		}
		if n := d.Name(); strings.Contains(n, ".journal") || strings.Contains(n, ".timings") || strings.Contains(n, ".edits") {
			return nil
		}
		if dir != "" && homes[filepath.Base(filepath.Dir(p))] != dir && workspaces[strings.SplitN(d.Name(), ".", 2)[0]] != dir {
			return nil
		}
		first, asked, answered := "", false, false
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<26)
		for sc.Scan() {
			var e struct {
				Kind    string `json:"Kind"`
				Content any    `json:"Content"`
			}
			if json.Unmarshal(sc.Bytes(), &e) != nil {
				continue
			}
			c, _ := e.Content.(string)
			switch e.Kind {
			case "user":
				if first == "" {
					first = c
				}
				if strings.Contains(strings.ToLower(c), want) {
					asked = true
					heard = p
				}
			case "assistant":
				if asked && strings.TrimSpace(c) != "" {
					answered = true
				}
			}
		}
		head, _, _ := strings.Cut(first, "\n")
		inDiscussion := strings.HasPrefix(first, "Discuss one item with the person") && strings.Contains(strings.ToLower(head), strings.ToLower(about))
		if asked && answered && (!discussion || inDiscussion) {
			found = p
		}
		if asked && discussion && !inDiscussion && heardElse == "" {
			heardElse = rel(home, p) + " (the main chat)"
			if strings.HasPrefix(first, "Discuss one item with the person") {
				heardElse = rel(home, p) + " (the discussion of " + strings.TrimPrefix(head, "Discuss one item with the person: ") + ")"
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		where := ""
		if discussion {
			where = " in a discussion"
		}
		if about != "" {
			where += " of " + about
		}
		if heardElse != "" {
			return "", fmt.Errorf("%q was sent, but not%s: in %s", text, where, heardElse)
		}
		if heard != "" {
			return "", fmt.Errorf("%q was sent (%s) but got no answer%s", text, rel(home, heard), where)
		}
		return "", fmt.Errorf("no message with %q%s", text, where)
	}
	return fmt.Sprintf("%q got an answer in %s", text, rel(home, found)), nil
}

func rel(home, p string) string {
	if r, err := filepath.Rel(home, p); err == nil {
		return "~/" + r
	}
	return p
}

// projectHomes is dun's projects.json: a project's slug → its folder.
func projectHomes(home string) map[string]string {
	var reg struct {
		Homes map[string]string `json:"homes"`
	}
	b, _ := os.ReadFile(filepath.Join(home, ".dun", "projects.json"))
	_ = json.Unmarshal(b, &reg)
	return reg.Homes
}

// sessionWorkspaces is dund's registry: a session's id → its folder.
func sessionWorkspaces(home string) map[string]string {
	var reg []struct {
		ID        string `json:"id"`
		Workspace string `json:"workspace"`
	}
	b, _ := os.ReadFile(filepath.Join(home, ".dun", "dund", "sessions.json"))
	_ = json.Unmarshal(b, &reg)
	out := map[string]string{}
	for _, r := range reg {
		out[r.ID] = r.Workspace
	}
	return out
}
