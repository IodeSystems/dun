package argv

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpx/schema"
)

// ctlSource serves a dunctl verb as a schema.Doc and Options: what a
// static verb table needs to be one more schema source.
func ctlSource(t *testing.T, v ctl.Verb) (schema.Doc, Options) {
	t.Helper()
	in, err := json.Marshal(v.Params)
	if err != nil {
		t.Fatal(err)
	}
	tool, _ := json.Marshal(map[string]any{"name": v.Name, "description": v.Help, "inputSchema": json.RawMessage(in)})
	d, err := schema.ParseTool(tool)
	if err != nil {
		t.Fatal(err)
	}
	o := Options{Cmd: "dunctl " + strings.TrimSpace(v.Group+" "+v.Name), Stdin: v.Stdin, DashNames: true, CommaStrings: true,
		Globals: []Global{{Name: "session", Show: "<id>", Desc: "the session (default $DUN_SESSION)"}}}
	for _, p := range v.Params {
		if p.Pos {
			o.Positional = append(o.Positional, p.Name)
		}
		if p.StdinOnly && p.Name == v.Stdin {
			o.StdinOnly = true
		}
	}
	return *d, o
}

func ctlVerb(t *testing.T, words ...string) ctl.Verb {
	t.Helper()
	for _, v := range ctl.Verbs {
		if v.Group == words[0] && v.Name == words[1] || v.Group == "" && v.Name == words[0] {
			return v
		}
	}
	t.Fatalf("no verb %v", words)
	return ctl.Verb{}
}

// argv parses dunctl's command lines as ctl.Parse does: same params, same
// --session, same refusals.
func TestCtlVerbsAsSchemaSource(t *testing.T) {
	cases := []struct {
		line  []string
		words int // how many of line name the verb
	}{
		{[]string{"plan", "add", "Fix the parser", "--done-when", "tests pass", "--needs", "1, 2", "--effort", "low", "--session", "s2"}, 2},
		{[]string{"plan", "add", "t", "--done_when=ok", "--report", "files"}, 2},
		{[]string{"plan", "start", "3"}, 2},
		{[]string{"plan", "close", "3", "--account", "done: go test passed"}, 2},
		{[]string{"plan", "show"}, 2},
		{[]string{"plan", "show", "4"}, 2},
		{[]string{"agent", "run", "--step", "2"}, 2},
		{[]string{"agent", "tell", "2", "more work"}, 2},
		{[]string{"agent", "ls", "--session=s9"}, 2},
		{[]string{"bash", "monitor", "1", "--every", "60s", "--mute", "on"}, 2},
		{[]string{"bash", "kill", "4", "--signal", "KILL"}, 2},
		{[]string{"ask", "why is the sky blue?"}, 1},
		{[]string{"recap", "--summary", "x", "--keep", "a,b", "--drop", "c d"}, 1},
		// refusals
		{[]string{"plan", "add", "t"}, 2},                        // --done-when required
		{[]string{"plan", "start"}, 2},                           // N missing
		{[]string{"plan", "start", "1", "2"}, 2},                 // too many
		{[]string{"plan", "close", "1", "--nope", "x"}, 2},       // unknown flag
		{[]string{"bash", "monitor", "1", "--mute", "maybe"}, 2}, // argv: not in the enum; ctl: takes it
	}
	for _, c := range cases {
		v := ctlVerb(t, c.line...)
		_, want, wantSess, _, werr := ctl.Parse(c.line)
		d, o := ctlSource(t, v)
		got, gerr := ParseWith(d, c.line[c.words:], nil, o)
		name := strings.Join(c.line, " ")
		if strings.Contains(name, "maybe") { // ctl does not check enums; argv does
			if gerr == nil {
				t.Errorf("%s: argv took a value outside the enum", name)
			}
			continue
		}
		if (werr != nil) != (gerr != nil) {
			t.Errorf("%s: ctl err %v, argv err %v", name, werr, gerr)
			continue
		}
		if werr != nil {
			continue
		}
		var gm map[string]any
		if err := json.Unmarshal(got.Args, &gm); err != nil {
			t.Fatal(err)
		}
		wb, _ := json.Marshal(want)
		var wm map[string]any
		_ = json.Unmarshal(wb, &wm)
		if !reflect.DeepEqual(gm, wm) {
			t.Errorf("%s:\n ctl  %s\n argv %s", name, wb, got.Args)
		}
		if got.Globals["session"] != wantSess {
			t.Errorf("%s: session %q, want %q", name, got.Globals["session"], wantSess)
		}
	}
}

func TestCtlStdinParam(t *testing.T) {
	d, o := ctlSource(t, ctlVerb(t, "plan", "add"))
	got, err := ParseWith(d, []string{"title", "--done-when", "x"}, strings.NewReader("## context\nlinks\n"), o)
	if err != nil || !strings.Contains(string(got.Args), `"body":"## context\nlinks\n"`) {
		t.Fatalf("%s %v", got.Args, err)
	}
	// body has no flag
	if _, err := ParseWith(d, []string{"title", "--done-when", "x", "--body", "b"}, nil, o); err == nil {
		t.Error("--body took a value; it is stdin only")
	}
	// blank stdin sets nothing; stdin with data wins over the flag
	r, ro := ctlSource(t, ctlVerb(t, "recap"))
	got, err = ParseWith(r, []string{"--summary", "flag"}, strings.NewReader("  \n"), ro)
	if err != nil || !strings.Contains(string(got.Args), `"summary":"flag"`) {
		t.Fatalf("%s %v", got.Args, err)
	}
	got, _ = ParseWith(r, []string{"--summary", "flag"}, strings.NewReader("piped"), ro)
	if !strings.Contains(string(got.Args), `"summary":"piped"`) {
		t.Fatalf("%s", got.Args)
	}
}

func TestCtlHelp(t *testing.T) {
	d, o := ctlSource(t, ctlVerb(t, "plan", "add"))
	h := HelpWith(d, o)
	for _, want := range []string{"dunctl plan add <title> --done-when <string> [< body] [flags]", "--needs <string,…>", "--session <id>", `fills "body"`, "[or argument 1]"} {
		if !strings.Contains(h, want) {
			t.Errorf("help lacks %q:\n%s", want, h)
		}
	}
	if strings.Contains(h, "--body") {
		t.Errorf("help shows --body:\n%s", h)
	}
}

func TestPositionalAndGlobals(t *testing.T) {
	d := tool(t, `{"name":"t","inputSchema":{"type":"object","properties":{"n":{"type":"integer"},"m":{"type":"string"},"v":{"type":"boolean"}},"required":["n"]}}`)
	o := Options{Positional: []string{"n", "m"}, Globals: []Global{{Name: "session"}}}
	got, err := ParseWith(d, []string{"--session", "s", "7", "--v", "--", "--literal"}, nil, o)
	if err != nil || string(got.Args) != `{"m":"--literal","n":7,"v":true}` || got.Globals["session"] != "s" {
		t.Fatalf("%s %v %v", got.Args, got.Globals, err)
	}
	if _, err := ParseWith(d, []string{"x"}, nil, o); err == nil || !strings.Contains(err.Error(), "not an integer") {
		t.Errorf("bad positional: %v", err)
	}
	if _, err := ParseWith(d, []string{"--n", "1", "2"}, nil, o); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("flag and positional: %v", err)
	}
	if _, err := ParseWith(d, nil, nil, o); err == nil || !strings.Contains(err.Error(), "<n>") {
		t.Errorf("missing positional: %v", err)
	}
	for _, bad := range []Options{{Positional: []string{"zz"}}, {Stdin: "n"}, {Globals: []Global{{Name: "m"}}}, {Globals: []Global{{Name: "json"}}}} {
		if _, err := ParseWith(d, nil, nil, bad); err == nil || !strings.HasPrefix(err.Error(), "argv:") {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	// zero Options: bare arguments stay refused
	if _, err := ParseWith(d, []string{"7"}, nil, Options{}); err == nil {
		t.Error("bare argument taken with no Positional")
	}
}
