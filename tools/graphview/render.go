package main

// --render: each screen state's states drawn by the real desk, in the
// sandbox, straight from a fixture (docs/graphs/README.md "States").

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// job is one browser page of a render machine (tools/uxdesk/browse.mjs
// render): the desk at /<hash> and size, the replay, a shot at each "shot
// <out>" and at out.
type job struct {
	Out    string   `json:"out,omitempty"`
	Hash   string   `json:"hash"`
	Size   string   `json:"size"`
	Replay []string `json:"replay,omitempty"`
}

// boot is one machine: a fixture loaded fresh, and the jobs it renders. A
// chain's states change the data, so a chain, at one size, has its own.
type boot struct {
	Fixture string
	Name    string
	Jobs    []job
	Outs    []string // every picture its jobs take
}

// renderOut is where a state's picture goes, under the renders directory.
func renderOut(g *Graph, n Node, st State, size string) string {
	return filepath.Join(g.Name, n.ID, st.Variant+"-"+size+".png")
}

// hashOf is the address that puts the desk in sel (desk/src/uxstate.ts).
func hashOf(sel map[string]string) string {
	b, _ := json.Marshal(sel) // map keys sorted: one state, one address
	// decodeURIComponent reads %20, not a query's +
	return "#ux=" + strings.ReplaceAll(url.QueryEscape(string(b)), "+", "%20")
}

// wanted is whether a graph's node is among the names asked for (graph or
// graph/node); none asks for all.
func wanted(names []string, g *Graph, n Node) bool {
	if len(names) == 0 {
		return true
	}
	for _, w := range names {
		if w == g.Name || w == g.Name+"/"+n.ID {
			return true
		}
	}
	return false
}

// plan is the machines that render the states of the nodes asked for.
func plan(gs []*Graph, names []string) ([]*boot, []string) {
	var errs []string
	byKey := map[string]*boot{}
	var order []string
	get := func(fixture, name string) *boot {
		k := fixture + "\x00" + name
		if byKey[k] == nil {
			byKey[k] = &boot{Fixture: fixture, Name: name}
			order = append(order, k)
		}
		return byKey[k]
	}
	type link struct {
		g  *Graph
		n  Node
		st State
	}
	chains := map[string][]link{}
	var chainOrder []string
	for _, g := range gs {
		for _, n := range g.Nodes {
			if !wanted(names, g, n) {
				continue
			}
			for _, st := range n.States {
				if st.Chain != "" {
					k := st.Fixture + "\x00" + st.Chain
					if chains[k] == nil {
						chainOrder = append(chainOrder, k)
					}
					chains[k] = append(chains[k], link{g, n, st})
					continue
				}
				b := get(st.Fixture, st.Fixture)
				for _, size := range st.sizes() {
					o := renderOut(g, n, st, size)
					b.Jobs = append(b.Jobs, job{Out: o, Hash: hashOf(st.Select), Size: size, Replay: st.Replay})
					b.Outs = append(b.Outs, o)
				}
			}
		}
	}
	// A chain: one replay, its states' pictures taken along it. Each
	// state's replay is the one before it and more, from one selection.
	for _, k := range chainOrder {
		ls := chains[k]
		sort.SliceStable(ls, func(i, j int) bool { return len(ls[i].st.Replay) < len(ls[j].st.Replay) })
		first := ls[0].st
		ok := true
		for i := 1; i < len(ls); i++ {
			prev, st := ls[i-1].st, ls[i].st
			if hashOf(st.Select) != hashOf(first.Select) || strings.Join(st.sizes(), ",") != strings.Join(first.sizes(), ",") {
				errs = append(errs, fmt.Sprintf("%s/%s: chain %s: its states share one selection and one set of sizes", ls[i].g.Name, ls[i].n.ID, st.Chain))
				ok = false
			}
			if len(st.Replay) < len(prev.Replay) || strings.Join(st.Replay[:len(prev.Replay)], "\n") != strings.Join(prev.Replay, "\n") {
				errs = append(errs, fmt.Sprintf("%s/%s: chain %s: its replay does not go on from %s's", ls[i].g.Name, ls[i].n.ID, st.Chain, ls[i-1].n.ID))
				ok = false
			}
		}
		if !ok {
			continue
		}
		for _, size := range first.sizes() {
			b := get(first.Fixture, first.Chain+"-"+size)
			var replay []string
			done := 0
			for _, l := range ls {
				replay = append(replay, l.st.Replay[done:]...)
				done = len(l.st.Replay)
				o := renderOut(l.g, l.n, l.st, size)
				replay = append(replay, "shot "+o)
				b.Outs = append(b.Outs, o)
			}
			b.Jobs = append(b.Jobs, job{Hash: hashOf(first.Select), Size: size, Replay: replay})
		}
	}
	var boots []*boot
	for _, k := range order {
		boots = append(boots, byKey[k])
	}
	return boots, errs
}

// result is one picture's line of the machine's results.jsonl.
type result struct {
	Out string `json:"out"`
	OK  bool   `json:"ok"`
	Why string `json:"why"`
}

// renderer runs the machines: bin/ux-desk render-build once, then bin/ux-desk
// render a machine, each under the gate lock when there is one (the lock is
// held a machine at a time, not for the run).
type renderer struct {
	root, out, lock string
	log             io.Writer
}

func (r *renderer) cmd(args ...string) *exec.Cmd {
	if r.lock != "" {
		args = append([]string{"flock", "-o", r.lock, "systemd-run", "--user", "--scope", "-q", "-p", "MemoryMax=16G"}, args...)
	}
	c := exec.Command(args[0], args[1:]...)
	c.Dir = r.root
	c.Stdout = r.log
	c.Stderr = r.log
	return c
}

// render draws the boots' states into out/renders and returns each
// picture's result.
func (r *renderer) render(boots []*boot) ([]result, error) {
	renders := filepath.Join(r.out, "renders")
	build := filepath.Join(r.out, "build")
	if err := os.MkdirAll(renders, 0o755); err != nil {
		return nil, err
	}
	fmt.Fprintf(r.log, "graph-view: building the sandbox's desk into %s\n", build)
	if err := r.cmd("bin/ux-desk", "render-build", build).Run(); err != nil {
		return nil, fmt.Errorf("bin/ux-desk render-build: %w", err)
	}
	var all []result
	for i, b := range boots {
		fmt.Fprintf(r.log, "graph-view: machine %d of %d: %s, %d pictures\n", i+1, len(boots), b.Name, len(b.Outs))
		jobsFile := filepath.Join(r.out, "jobs-"+b.Name+".json")
		data, _ := json.MarshalIndent(b.Jobs, "", " ")
		if err := os.WriteFile(jobsFile, data, 0o644); err != nil {
			return nil, err
		}
		resFile := filepath.Join(renders, "results.jsonl")
		_ = os.Remove(resFile)
		c := r.cmd("bin/ux-desk", "render", b.Fixture, jobsFile, renders)
		c.Env = append(os.Environ(), "UX_PREBUILT="+build)
		runErr := c.Run()
		got := map[string]result{}
		if f, err := os.Open(resFile); err == nil {
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				var res result
				if json.Unmarshal(sc.Bytes(), &res) == nil {
					got[res.Out] = res
				}
			}
			f.Close()
		}
		for _, o := range b.Outs {
			res, ok := got[o]
			if !ok {
				why := "the machine did not draw it"
				if runErr != nil {
					why = "the machine stopped: " + runErr.Error()
				}
				res = result{Out: o, Why: why}
			}
			all = append(all, res)
		}
		_ = os.Remove(jobsFile)
	}
	return all, nil
}
