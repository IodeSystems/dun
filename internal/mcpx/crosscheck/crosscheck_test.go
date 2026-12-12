// Package crosscheck runs the generated Python and TS modules of every tool
// snapshot through their runtimes against one fake ctl server, and requires the
// two languages to send the same requests and report the same outcomes for the
// call fixtures (internal/mcpx/testdata/calls).
package crosscheck

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	jsclient "github.com/iodesystems/dun/clients/js"
	pyclient "github.com/iodesystems/dun/clients/python"
	"github.com/iodesystems/dun/internal/mcpx/gen/python"
	"github.com/iodesystems/dun/internal/mcpx/gen/ts"
	"github.com/iodesystems/dun/internal/mcpx/schema"
)

const (
	snapDir = "../testdata/tools"
	callDir = "../testdata/calls"
)

// scenarios are the call fixtures every language must agree on.
var scenarios = []string{
	"13-call-text", "14-call-structured", "15-call-is-error", "17-call-image-spill",
	"19-call-stale-ran", "24-call-needs-login", "33-no-socket",
}

type fixture struct {
	Name  string          `json:"name"`
	Reply json.RawMessage `json:"reply"`
	Exit  int             `json:"exit"`
}

type job struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args"`
}

type outcome struct {
	Tool       string          `json:"tool"`
	Skip       string          `json:"skip"`
	Kind       string          `json:"kind"`
	Code       string          `json:"code"`
	Exit       int             `json:"exit"`
	Text       string          `json:"text"`
	Content    json.RawMessage `json:"content"`
	Structured json.RawMessage `json:"structured"`
	Files      json.RawMessage `json:"files"`
	Stale      bool            `json:"stale"`
	Warned     int             `json:"warned"`
}

// fakeServer answers every request with reply (its id swapped in) and records them.
type fakeServer struct {
	path  string
	ln    net.Listener
	mu    sync.Mutex
	reqs  []map[string]any
	reply map[string]any
}

func newFake(t *testing.T, path string, reply json.RawMessage) *fakeServer {
	t.Helper()
	f := &fakeServer{path: path}
	if err := json.Unmarshal(reply, &f.reply); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", f.path)
	if err != nil {
		t.Fatal(err)
	}
	f.ln = ln
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, err := bufio.NewReaderSize(c, 1<<20).ReadBytes('\n')
				if err != nil {
					return
				}
				var req map[string]any
				if json.Unmarshal(line, &req) != nil {
					return
				}
				f.mu.Lock()
				f.reqs = append(f.reqs, req)
				f.mu.Unlock()
				rep := map[string]any{}
				for k, v := range f.reply {
					rep[k] = v
				}
				rep["id"] = req["id"]
				b, _ := json.Marshal(rep)
				c.Write(append(b, '\n'))
			}()
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return f
}

// requests returns the recorded calls reduced to what the generated code decides.
func (f *fakeServer) requests(only map[string]bool) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, r := range f.reqs {
		p, _ := r["params"].(map[string]any)
		if n, _ := p["tool"].(string); !only[n] {
			continue
		}
		out = append(out, map[string]any{"method": r["method"], "server": p["server"], "tool": p["tool"], "args": p["args"], "hash": p["hash"]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["tool"].(string) < out[j]["tool"].(string) })
	return out
}

func writeTree(t *testing.T, root string, fsys interface {
	ReadFile(string) ([]byte, error)
}, names []string) {
	t.Helper()
	for _, n := range names {
		b, err := fsys.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(root, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// sampleArgs builds a value for each required property from its raw schema.
func sampleArgs(in json.RawMessage) map[string]any {
	var s struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	json.Unmarshal(in, &s)
	args := map[string]any{}
	for _, name := range s.Required {
		var p struct {
			Type any   `json:"type"`
			Enum []any `json:"enum"`
		}
		json.Unmarshal(s.Properties[name], &p)
		switch {
		case len(p.Enum) > 0:
			args[name] = p.Enum[0]
		case p.Type == "integer" || p.Type == "number":
			args[name] = 1
		case p.Type == "boolean":
			args[name] = true
		case p.Type == "array":
			args[name] = []any{}
		case p.Type == "object":
			args[name] = map[string]any{}
		default:
			args[name] = "x"
		}
	}
	return args
}

// run runs one language's harness and answers its outcomes. It does not
// fail t: the two languages run side by side, one in a goroutine.
func run(env []string, name string, args ...string) ([]outcome, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}, env...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %v\n%s", name, err, stderr.String())
	}
	var out []outcome
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("%s output: %v\n%s", name, err, b)
	}
	return out, nil
}

func TestGeneratedModulesAgree(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	root := t.TempDir()
	pylib := filepath.Join(root, "py")
	pkg := filepath.Join(root, "node", "@iodesystems", "dun-mcp")
	writeTree(t, pylib, pyclient.FS, []string{"dun_mcp/__init__.py", "dun_mcp/_runtime.py", "dun_mcp/servers/__init__.py"})
	writeTree(t, pkg, jsclient.FS, []string{"package.json", "runtime.js", "runtime.d.ts", "index.js", "index.d.ts", "register.mjs", "hooks.mjs"})
	harnessPy, _ := filepath.Abs("testdata/harness.py")
	harnessJS, _ := filepath.Abs("testdata/harness.mjs")
	jsEnv := "NODE_OPTIONS=--import " + filepath.Join(pkg, "register.mjs")

	fixtures := map[string]fixture{}
	for _, s := range scenarios {
		b, err := os.ReadFile(filepath.Join(callDir, s+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var f fixture
		if err := json.Unmarshal(b, &f); err != nil {
			t.Fatal(err)
		}
		fixtures[s] = f
	}

	snaps, _ := filepath.Glob(filepath.Join(snapDir, "*.json"))
	if len(snaps) == 0 {
		t.Fatal("no snapshots")
	}
	for _, snap := range snaps {
		server := strings.TrimSuffix(filepath.Base(snap), ".json")
		raw, _ := os.ReadFile(snap)
		docs, err := schema.ParseToolsList(raw)
		if err != nil {
			t.Fatal(err)
		}
		var list struct {
			Tools []struct {
				Name        string          `json:"name"`
				InputSchema json.RawMessage `json:"inputSchema"`
			} `json:"tools"`
		}
		json.Unmarshal(raw, &list)
		typed := map[string]bool{}
		hashes := map[string]string{}
		for _, d := range docs {
			typed[d.Name] = d.Output != nil
			hashes[d.Name] = d.Hash
		}
		var jobs []job
		for _, tl := range list.Tools {
			jobs = append(jobs, job{tl.Name, sampleArgs(tl.InputSchema)})
		}
		work := t.TempDir()
		jobsFile := filepath.Join(work, "jobs.json")
		jb, _ := json.Marshal(jobs)
		os.WriteFile(jobsFile, jb, 0o644)
		modName := python.ModuleName(server)
		os.MkdirAll(filepath.Join(pylib, "dun_mcp", "servers"), 0o755)
		os.WriteFile(filepath.Join(pylib, "dun_mcp", "servers", modName+".py"), python.Emit(server, docs, "cross"), 0o644)
		os.MkdirAll(filepath.Join(pkg, "servers"), 0o755)
		for _, f := range ts.Emit(server, docs, "cross") {
			os.WriteFile(filepath.Join(pkg, "servers", f.Name), f.Content, 0o644)
		}

		for _, sc := range scenarios {
			fx := fixtures[sc]
			t.Run(server+"/"+fx.Name, func(t *testing.T) {
				// Every module is written before any subtest runs (a
				// parallel subtest starts once this loop is done), and each
				// has its own sockets and work: they run side by side. One
				// at a time they were the package's 36-50 s.
				t.Parallel()
				dir, err := os.MkdirTemp("", "xc")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.RemoveAll(dir) })
				var srvs [2]*fakeServer
				if fx.Exit != 4 {
					for i, n := range []string{"py", "js"} {
						srvs[i] = newFake(t, filepath.Join(dir, n+".sock"), fx.Reply)
					}
				}
				envFor := func(i int) []string {
					var e []string
					if fx.Exit == 4 {
						return append(e, "DUN_CTL="+filepath.Join(dir, "missing.sock"), "DUN_SESSION_TOKEN=t", "DUN_SESSION=s1")
					}
					return append(e, "DUN_CTL="+srvs[i].path, "DUN_SESSION_TOKEN=t", "DUN_SESSION=s1")
				}
				var pyOut []outcome
				var pyErr error
				pyDone := make(chan struct{})
				go func() {
					defer close(pyDone)
					pyOut, pyErr = run(envFor(0), py, "-I", "-B", harnessPy, pylib, modName, jobsFile)
				}()
				jsOut, jsErr := run(append(envFor(1), jsEnv), node, harnessJS, filepath.Join(pkg, "servers", server+".js"), jobsFile)
				<-pyDone
				if pyErr != nil || jsErr != nil {
					t.Fatalf("py: %v\njs: %v", pyErr, jsErr)
				}

				jsBy := map[string]outcome{}
				for _, o := range jsOut {
					jsBy[o.Tool] = o
				}
				both := 0
				ran := map[string]bool{}
				for _, p := range pyOut {
					j := jsBy[p.Tool]
					if p.Skip != "" || j.Skip != "" {
						continue
					}
					both++
					ran[p.Tool] = true
					if !sameOutcome(p, j) {
						pb, _ := json.Marshal(p)
						jb, _ := json.Marshal(j)
						t.Errorf("%s differs\n py %s\n js %s", p.Tool, pb, jb)
					}
					checkAgainstFixture(t, fx, typed[p.Tool], p)
				}
				if both == 0 {
					t.Fatalf("no tool of %s ran in both languages\n py %v\n js %v", server, pyOut, jsOut)
				}
				if fx.Exit != 4 {
					rp, rj := srvs[0].requests(ran), srvs[1].requests(ran)
					if !reflect.DeepEqual(rp, rj) {
						t.Errorf("requests differ:\n py %v\n js %v", rp, rj)
					}
					for _, r := range rp {
						if r["server"] != server || r["method"] != "mcp.call" || r["hash"] != hashes[r["tool"].(string)] {
							t.Errorf("bad request %v", r)
						}
					}
				}
			})
		}
	}
}

func sameOutcome(a, b outcome) bool {
	norm := func(r json.RawMessage) string {
		var v any
		if len(r) == 0 {
			return "null"
		}
		json.Unmarshal(r, &v)
		if l, ok := v.([]any); ok && len(l) == 0 {
			v = nil
		}
		o, _ := json.Marshal(v)
		return string(o)
	}
	return a.Kind == b.Kind && a.Code == b.Code && a.Exit == b.Exit && a.Text == b.Text &&
		a.Stale == b.Stale && a.Warned == b.Warned &&
		norm(a.Content) == norm(b.Content) && norm(a.Structured) == norm(b.Structured) && norm(a.Files) == norm(b.Files)
}

// checkAgainstFixture holds the outcome to what the fixture says, whichever language gave it.
func checkAgainstFixture(t *testing.T, fx fixture, typed bool, o outcome) {
	t.Helper()
	var rep struct {
		Result struct {
			IsError    bool            `json:"is_error"`
			Stale      bool            `json:"stale"`
			Structured json.RawMessage `json:"structured"`
		} `json:"result"`
		Error *struct{ Code string } `json:"error"`
	}
	json.Unmarshal(fx.Reply, &rep)
	switch {
	case fx.Exit == 4:
		if o.Kind != "error" || o.Code != "no_socket" || o.Exit != 4 {
			t.Errorf("%s: want no_socket exit 4, got %+v", o.Tool, o)
		}
	case rep.Error != nil:
		if o.Kind != "error" || o.Code != rep.Error.Code || o.Exit != fx.Exit {
			t.Errorf("%s: want error %s exit %d, got %+v", o.Tool, rep.Error.Code, fx.Exit, o)
		}
	case rep.Result.IsError:
		if o.Kind != "error" || o.Code != "is_error" || o.Exit != 1 {
			t.Errorf("%s: want ToolError exit 1, got %+v", o.Tool, o)
		}
	default:
		want := "result"
		if typed && len(rep.Result.Structured) > 0 && rep.Result.Structured[0] == '{' {
			want = "structured"
		}
		if o.Kind != want {
			t.Errorf("%s: want %s, got %s", o.Tool, want, o.Kind)
		}
		if rep.Result.Stale && o.Warned != 1 {
			t.Errorf("%s: stale reply warned %d times, want 1", o.Tool, o.Warned)
		}
	}
}
