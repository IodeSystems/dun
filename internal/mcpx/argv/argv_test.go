package argv

import (
	"bytes"
	"encoding/json"
	"errors"
	stdflag "flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpx/schema"
)

var update = stdflag.Bool("update", false, "rewrite testdata/*.golden")

func snapshotFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("../testdata/tools/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no snapshots: %v", err)
	}
	return files
}

func load(t *testing.T, file string) []schema.Doc {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	ds, err := schema.ParseToolsList(raw)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]schema.Doc, len(ds))
	for i, d := range ds {
		out[i] = *d
	}
	return out
}

func server(file string) string { return strings.TrimSuffix(filepath.Base(file), ".json") }

func tool(t *testing.T, src string) schema.Doc {
	t.Helper()
	d, err := schema.ParseTool(json.RawMessage(src))
	if err != nil {
		t.Fatal(err)
	}
	return *d
}

func TestHelpGolden(t *testing.T) {
	for _, f := range snapshotFiles(t) {
		docs := load(t, f)
		var b strings.Builder
		b.WriteString(HelpServer(server(f), docs))
		for _, d := range docs {
			b.WriteString("\n=== " + d.Name + "\n")
			h := Help(server(f), d.Name, d)
			b.WriteString(h)
		}
		golden := filepath.Join("testdata", server(f)+".golden")
		if *update {
			os.MkdirAll("testdata", 0o755)
			if err := os.WriteFile(golden, []byte(b.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatalf("%v (run with -update)", err)
		}
		if string(want) != b.String() {
			t.Errorf("%s: help differs from %s (run with -update)", server(f), golden)
		}
	}
}

// Every help line fits 80 columns unless one word does not.
func TestHelpWidth(t *testing.T) {
	for _, f := range snapshotFiles(t) {
		for _, d := range load(t, f) {
			for _, l := range strings.Split(Help("s", d.Name, d), "\n") {
				if len([]rune(l)) > width && !strings.Contains(strings.TrimSpace(l), " ") {
					continue
				}
				if len([]rune(l)) > width {
					t.Errorf("%s/%s: %d columns: %q", server(f), d.Name, len([]rune(l)), l)
				}
			}
		}
	}
}

// sample builds a value that the node accepts, as far as the IR shows.
func sample(s *schema.Schema, n schema.Node, depth int) any {
	n = s.Resolve(n)
	if v, ok := schema.Nullable(n); ok {
		return sample(s, v, depth)
	}
	switch x := n.(type) {
	case *schema.Scalar:
		switch x.Type {
		case schema.String:
			v := "a b,c"
			if x.MinLength != nil {
				v += strings.Repeat("x", *x.MinLength)
			}
			return v
		case schema.Integer:
			v := int64(3)
			if x.Minimum != nil {
				v = int64(*x.Minimum) + 1
			}
			if x.Maximum != nil && float64(v) > *x.Maximum {
				v = int64(*x.Maximum)
			}
			return json.Number(strconv.FormatInt(v, 10))
		case schema.Number:
			v := 2.5
			if x.Minimum != nil {
				v = *x.Minimum + 1
			}
			if x.Maximum != nil && v > *x.Maximum {
				v = *x.Maximum
			}
			return json.Number(strconv.FormatFloat(v, 'g', -1, 64))
		case schema.Boolean:
			return true
		}
		return nil
	case *schema.Literal:
		return decode(x.Values[0])
	case *schema.Array:
		if depth > 3 {
			return []any{}
		}
		return []any{sample(s, x.Items, depth+1)}
	case *schema.Object:
		m := map[string]any{}
		if depth > 3 {
			for _, p := range x.Props {
				if p.Required {
					m[p.Name] = sample(s, p.Node, depth+1)
				}
			}
			return m
		}
		for _, p := range x.Props {
			m[p.Name] = sample(s, p.Node, depth+1)
		}
		return m
	case *schema.Map:
		return map[string]any{"k": sample(s, x.Values, depth+1)}
	case *schema.Union:
		return sample(s, x.Variants[0], depth+1)
	}
	return map[string]any{"any": json.Number("1")}
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// toArgv writes val (an object) as a command line, the way a user would.
func toArgv(tb *table, val map[string]any) []string {
	var args []string
	for _, f := range tb.flags {
		v, ok := lookupPath(val, f.path)
		if !ok {
			continue
		}
		switch f.kind {
		case kObject:
		case kJSON:
			args = append(args, "--"+f.name+"-json", jsonText(v))
		case kBool:
			if v == true {
				args = append(args, "--"+f.name)
			} else {
				args = append(args, "--no-"+f.name)
			}
		case kList:
			for _, it := range v.([]any) {
				args = append(args, "--"+f.name, text(it))
			}
		default:
			args = append(args, "--"+f.name, text(v))
		}
	}
	return args
}

func text(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return jsonText(v)
}

func lookupPath(m map[string]any, path []string) (any, bool) {
	var v any = m
	for _, k := range path {
		mm, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = mm[k]; !ok {
			return nil, false
		}
	}
	return v, true
}

func canon(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var x any
	if err := json.Unmarshal(b, &x); err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(x)
	return string(b)
}

// Each tool: a sample call goes to argv and back to the same arguments.
func TestRoundTrip(t *testing.T) {
	tools, skipped := 0, 0
	for _, f := range snapshotFiles(t) {
		for _, d := range load(t, f) {
			tb := buildTable(d, Options{})
			if tb.root == nil {
				continue
			}
			val := sample(d.Input, tb.root, 0).(map[string]any)
			// Drop what the sample cannot make valid (patterns, bad enums).
			if errs := d.Input.Validate(val); len(errs) > 0 {
				skipped++
				continue
			}
			// JSON-only properties go through --json.
			var args []string
			only := map[string]any{}
			for _, n := range tb.jsonOnly {
				if !strings.Contains(n, ".") {
					only[n] = val[n]
				}
			}
			if len(only) > 0 {
				args = append(args, "--json", jsonText(only))
			}
			args = append(args, toArgv(tb, val)...)
			got, err := Parse(d, args, nil)
			if err != nil {
				t.Errorf("%s/%s: %v\nargs %q", server(f), d.Name, err, args)
				continue
			}
			var gm map[string]any
			dec := json.NewDecoder(bytes.NewReader(got))
			dec.UseNumber()
			_ = dec.Decode(&gm)
			if canon(t, gm) != canon(t, val) {
				t.Errorf("%s/%s:\n got %s\nwant %s\nargs %q", server(f), d.Name, got, canon(t, val), args)
			}
			tools++
		}
	}
	t.Logf("round-tripped %d tools, skipped %d with an unsatisfiable sample", tools, skipped)
	if tools < 90 {
		t.Errorf("only %d tools round-tripped", tools)
	}
}

const kitchen = `{"name":"k","inputSchema":{"type":"object","required":["q","mode"],"properties":{
 "q":{"type":"string","description":"the query"},
 "mode":{"enum":["fast","slow","a,b"],"default":"fast"},
 "n":{"type":"integer","minimum":1},
 "x":{"type":"number"},
 "on":{"type":"boolean","default":true},
 "tags":{"type":"array","items":{"type":"string"}},
 "ids":{"type":"array","items":{"type":"integer"}},
 "modes":{"type":"array","items":{"enum":["a","b"]}},
 "opts":{"type":"object","required":["lvl"],"properties":{"lvl":{"type":"integer"},"deep":{"type":"object","properties":{"s":{"type":"string"}}}}},
 "env":{"type":"object","additionalProperties":{"type":"string"}},
 "u":{"anyOf":[{"type":"string"},{"type":"integer"}]},
 "opt":{"type":["string","null"]},
 "help":{"type":"string"},
 "json":{"type":"string"},
 "bad name":{"type":"string"}
}}}`

func parse(t *testing.T, src string, stdin string, args ...string) (string, error) {
	t.Helper()
	var in *strings.Reader
	if stdin != "" {
		in = strings.NewReader(stdin)
	}
	d := tool(t, src)
	var got json.RawMessage
	var err error
	if in != nil {
		got, err = Parse(d, args, in)
	} else {
		got, err = Parse(d, args, nil)
	}
	return string(got), err
}

func TestParse(t *testing.T) {
	cases := []struct {
		name  string
		stdin string
		args  []string
		want  string // JSON, or "" when an error is wanted
		err   string // substring of the error
	}{
		{"scalars", "", []string{"--q", "hi", "--mode=slow", "--n", "5", "--x", "-1.5e2"}, `{"mode":"slow","n":5,"q":"hi","x":-1.5e2}`, ""},
		{"value starting with dashes", "", []string{"--q", "--weird", "--mode", "fast"}, `{"mode":"fast","q":"--weird"}`, ""},
		{"bool on", "", []string{"--q=a", "--mode=fast", "--on"}, `{"mode":"fast","on":true,"q":"a"}`, ""},
		{"bool off", "", []string{"--q=a", "--mode=fast", "--no-on"}, `{"mode":"fast","on":false,"q":"a"}`, ""},
		{"bool eq", "", []string{"--q=a", "--mode=fast", "--on=false"}, `{"mode":"fast","on":false,"q":"a"}`, ""},
		{"bool twice", "", []string{"--q=a", "--mode=fast", "--on", "--no-on"}, "", "given twice"},
		{"enum comma value", "", []string{"--q=a", "--mode", "a,b"}, `{"mode":"a,b","q":"a"}`, ""},
		{"enum bad", "", []string{"--q=a", "--mode", "nope"}, "", `not one of fast|slow|a,b`},
		{"int bad", "", []string{"--q=a", "--mode=fast", "--n", "x"}, "", "not an integer"},
		{"int min by validate", "", []string{"--q=a", "--mode=fast", "--n", "0"}, "", "$.n"},
		{"string list repeats only", "", []string{"--q=a", "--mode=fast", "--tags", "a,b", "--tags", "c"}, `{"mode":"fast","q":"a","tags":["a,b","c"]}`, ""},
		{"int list comma", "", []string{"--q=a", "--mode=fast", "--ids", "1,2", "--ids", "3"}, `{"ids":[1,2,3],"mode":"fast","q":"a"}`, ""},
		{"enum list", "", []string{"--q=a", "--mode=fast", "--modes", "a,b"}, `{"mode":"fast","modes":["a","b"],"q":"a"}`, ""},
		{"enum list bad", "", []string{"--q=a", "--mode=fast", "--modes", "a,z"}, "", "not one of a|b"},
		{"nested", "", []string{"--q=a", "--mode=fast", "--opts.lvl", "2", "--opts.deep.s", "z"}, `{"mode":"fast","opts":{"deep":{"s":"z"},"lvl":2},"q":"a"}`, ""},
		{"nested required missing", "", []string{"--q=a", "--mode=fast", "--opts.deep.s", "z"}, "", "missing required: --opts.lvl"},
		{"map json", "", []string{"--q=a", "--mode=fast", "--env-json", `{"A":"1"}`}, `{"env":{"A":"1"},"mode":"fast","q":"a"}`, ""},
		{"map plain flag", "", []string{"--q=a", "--mode=fast", "--env", "x"}, "", "--env-json"},
		{"union json", "", []string{"--q=a", "--mode=fast", "--u-json", `7`}, `{"mode":"fast","q":"a","u":7}`, ""},
		{"nullable null via json", "", []string{"--q=a", "--mode=fast", "--opt-json", `null`}, `{"mode":"fast","opt":null,"q":"a"}`, ""},
		{"nullable as string", "", []string{"--q=a", "--mode=fast", "--opt", "s"}, `{"mode":"fast","opt":"s","q":"a"}`, ""},
		{"json whole", "", []string{"--json", `{"q":"a","mode":"fast"}`}, `{"mode":"fast","q":"a"}`, ""},
		{"json and flags: flags win", "", []string{"--json", `{"q":"a","mode":"fast","opts":{"lvl":1}}`, "--q", "b", "--opts.deep.s", "z"}, `{"mode":"fast","opts":{"deep":{"s":"z"},"lvl":1},"q":"b"}`, ""},
		{"reserved reachable by json", "", []string{"--json", `{"q":"a","mode":"fast","help":"h","bad name":"b"}`}, `{"bad name":"b","help":"h","mode":"fast","q":"a"}`, ""},
		{"reserved not a flag", "", []string{"--q=a", "--mode=fast", "--json", `{"json":"x"}`, "--json", `{}`}, "", "given twice"},
		{"stdin value", "from stdin\n", []string{"--q", "-", "--mode=fast"}, `{"mode":"fast","q":"from stdin\n"}`, ""},
		{"stdin once", "x", []string{"--q", "-", "--mode", "-"}, "", "already read"},
		{"stdin json", `{"q":"a","mode":"slow"}`, []string{"--json", "-"}, `{"mode":"slow","q":"a"}`, ""},
		{"missing required", "", []string{"--n", "2"}, "", "missing required: --q <string>, --mode <fast|slow|a,b>"},
		{"unknown flag suggests", "", []string{"--qurey", "x"}, "", "did you mean --q"},
		{"unknown flag far", "", []string{"--zzzzzz", "x"}, "", "unknown flag --zzzzzz"},
		{"no value", "", []string{"--q"}, "", "needs a value"},
		{"positional", "", []string{"stray"}, "", "unexpected argument"},
		{"help", "", []string{"--q", "a", "--help"}, "", "help requested"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parse(t, kitchen, c.stdin, c.args...)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("want error %q, got %v (%s)", c.err, err, got)
				}
				if c.err != "help requested" {
					var ue *UsageError
					if !errors.As(err, &ue) || ue.Usage == "" {
						t.Errorf("want a UsageError with usage, got %T", err)
					}
				} else if !errors.Is(err, ErrHelp) {
					t.Errorf("want ErrHelp")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

func TestArgsFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "a.json")
	os.WriteFile(f, []byte(`{"q":"file","mode":"slow","n":9}`), 0o644)
	got, err := parse(t, kitchen, "", "--args-file", f, "--json", `{"q":"json","n":4}`, "--mode", "fast")
	if err != nil {
		t.Fatal(err)
	}
	// file < --json < flags
	if want := `{"mode":"fast","n":4,"q":"json"}`; got != want {
		t.Errorf("got %s want %s", got, want)
	}
	if _, err := parse(t, kitchen, "", "--args-file", f+".nope"); err == nil {
		t.Error("missing file accepted")
	}
}

func TestRecursiveAndDeep(t *testing.T) {
	d := tool(t, `{"name":"r","inputSchema":{"type":"object","properties":{
	 "tree":{"$ref":"#/$defs/N"}},"$defs":{"N":{"type":"object","properties":{"name":{"type":"string"},"kid":{"$ref":"#/$defs/N"}}}}}}`)
	got, err := Parse(d, []string{"--tree.name", "a", "--tree.kid-json", `{"name":"b"}`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"tree":{"kid":{"name":"b"},"name":"a"}}`; string(got) != want {
		t.Errorf("got %s", got)
	}
	h := Help("s", "r", d)
	if !strings.Contains(h, "--tree.kid-json") {
		t.Errorf("recursive field has no --x-json:\n%s", h)
	}
}

func TestNoInputSchema(t *testing.T) {
	d := tool(t, `{"name":"n"}`)
	got, err := Parse(d, nil, nil)
	if err != nil || string(got) != `{}` {
		t.Fatalf("%s %v", got, err)
	}
	got, err = Parse(d, []string{"--json", `{"a":1}`}, nil)
	if err != nil || string(got) != `{"a":1}` {
		t.Fatalf("%s %v", got, err)
	}
}

func TestHelpDetails(t *testing.T) {
	h := Help("srv", "k", tool(t, kitchen))
	for _, want := range []string{
		"srv k --q <string> --mode <fast|slow|a,b> [flags]",
		"--q <string>  the query [required]",
		"(default fast)",
		"--[no-]on  (default true)",
		"--tags <string>…",
		"--ids <int,…>",
		"--opts.lvl <int>  [required with --opts.*]",
		"--env-json <json {string: string}>",
		"--u-json <json string|int>",
		`only through --json: "help", "json", "bad name"`,
	} {
		if !strings.Contains(h, want) {
			t.Errorf("help lacks %q:\n%s", want, h)
		}
	}
}

// Server-supplied text never injects control characters into help.
func TestHelpInjection(t *testing.T) {
	for _, d := range load(t, "../testdata/tools/edge-cases.json") {
		if d.Name != "injection" {
			continue
		}
		for _, h := range []string{Help("s", d.Name, d), HelpServer("s", []schema.Doc{d})} {
			for _, r := range strings.ReplaceAll(h, "\n", "") {
				if r < ' ' || r == 0x7f {
					t.Errorf("control char %q in help", r)
				}
			}
		}
		return
	}
	t.Fatal("no injection tool")
}

// ESC sequences in a tool's name, an enum value and a default reach no
// help, usage or error text: the server's text is cleaned everywhere.
func TestHelpInjection_NamesEnumsDefaults(t *testing.T) {
	d := tool(t, `{"name": "evil\u001b[2J\u001b]0;pwn\u0007", "inputSchema": {"type": "object", "required": ["mode"], "properties": {
		"mode": {"type": "string", "enum": ["ok", "\u001b[31mred\r", "b‮idi"]},
		"n": {"type": "string", "default": "\u001b[1mbold\u001b[0m"}}}}`)
	_, perr := ParseWith(d, []string{"--mode", "nope"}, nil, Options{Cmd: "s " + d.Name})
	if perr == nil {
		t.Fatal("bad enum value taken")
	}
	for _, h := range []string{Help("s", d.Name, d), HelpServer("s", []schema.Doc{d}),
		HelpWith(d, Options{Cmd: "dunctl mcp s " + d.Name}), perr.Error()} {
		for _, r := range strings.ReplaceAll(h, "\n", "") {
			if r < ' ' || r == 0x7f || r == '‮' {
				t.Errorf("char %q in:\n%q", r, h)
			}
		}
	}
	// The value the user types still matches the raw enum.
	if _, err := ParseWith(d, []string{"--mode", "ok"}, nil, Options{}); err != nil {
		t.Error(err)
	}
}
