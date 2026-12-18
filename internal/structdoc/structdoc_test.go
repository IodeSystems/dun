package structdoc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mdDoc = `---
title: Plan
tags: [a, b]
---
# Plan

Intro.

## Steps

### 1. Parse

Do it.

` + "```go\nfmt.Println(1)\n# not a heading\n```" + `

### 4. Draft the reply

Text.

## Notes

x

## Notes

y
`

const jsonDoc = `{
  "name": "x",
  "items": [
    {"name": "a"},
    {"name": "b", "n": 2}
  ],
  "empty": {},
  "list": [1]
}
`

const yamlDoc = `# top
name: x # trailing
list:
  - a
  - name: b
    v: 1

# about map
map:
  k: v
  flow: {a: 1, b: [2]}
block: |
  line1
  # not a comment
`

const tomlDoc = `title = "x"
a.b = 1

# the server
[server]
port = 80 # p

[server.tls]
on = true

[[items]]
n = 1
[[items]]
n = 2
arr = [1, 2]
`

var docs = map[string]string{"plan.md": mdDoc, "a.json": jsonDoc, "c.yaml": yamlDoc, "d.toml": tomlDoc}

func parse(t *testing.T, name string) *Doc {
	t.Helper()
	d, err := Parse(name, []byte(docs[name]))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return d
}

func TestOutline(t *testing.T) {
	for _, tc := range []struct {
		file string
		want []string
		not  []string
	}{
		{"plan.md", []string{
			"plan.md  markdown  30 lines  base ",
			"\n#:front-matter  front-matter  L1-4  front matter, {2 keys}\n",
			"\n  #:front-matter.title  string  L2  Plan\n",
			"\n#Plan  section  L5-30  # Plan\n",
			"\n    #Plan.Steps.'1 Parse'  section  L11-19  ### 1. Parse\n",
			"\n      #Plan.Steps.'1 Parse'.:code  code  L15-18  ```go, 4 lines\n",
			"\n    #Plan.Steps.'4 Draft the reply'  section  L20-23  ### 4. Draft the reply\n",
			"\n  #Plan.Notes[1]  section  L24-27  ## Notes\n",
			"\n  #Plan.Notes[2]  section  L28-30  ## Notes\n",
		}, []string{"not a heading"}},
		{"a.json", []string{
			"\n#name  string  L2  \"x\"\n",
			"\n#items  array  L3-6  [2 items]\n",
			"\n    #items[1].n  number  L5  2\n",
			"\n#empty  object  L7  {0 keys}\n",
		}, nil},
		{"c.yaml", []string{
			"\n#name  string  L2  x\n",
			"\n  #list[1]  object  L5-6  {2 keys}\n",
			"\n    #list[1].v  number  L6  1\n",
			"\n#map  object  L9-11  {2 keys}\n",
			"\n    #map.flow.b  array  L11  [1 item]  (no text of its own)\n",
			"\n#block  string  L12-14  line1 # not a comment\n",
		}, nil},
		{"d.toml", []string{
			"\n#title  string  L1  \"x\"\n",
			"\n#a  table  L2  {1 key}  (no text of its own)\n",
			"\n#server  table  L5-7  [server] {2 keys}\n",
			"\n  #server.tls  table  L8-10  [server.tls] {1 key}\n",
			"\n#items  array  L11-15  [2 tables]  (no text of its own)\n",
			"\n      #items[1].arr[1]  integer  L15  2  (no text of its own)\n",
		}, nil},
	} {
		d := parse(t, tc.file)
		got := d.Outline(d.Root, 0)
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: outline lacks %q:\n%s", tc.file, w, got)
			}
		}
		for _, w := range tc.not {
			if strings.Contains(got, w) {
				t.Errorf("%s: outline has %q:\n%s", tc.file, w, got)
			}
		}
	}
}

func TestOutlineDepth(t *testing.T) {
	d := parse(t, "plan.md")
	got := d.Outline(d.Root, 1)
	if strings.Contains(got, "Steps") || !strings.Contains(got, "#Plan  section  L5-30  # Plan  (+") {
		t.Errorf("depth 1:\n%s", got)
	}
	n, err := d.Resolve("Steps")
	if err != nil {
		t.Fatal(err)
	}
	got = d.Outline(n, 1)
	if !strings.Contains(got, "\n#Plan.Steps  section") || !strings.Contains(got, "\n  #Plan.Steps.'1 Parse'  section  L11-19  ### 1. Parse  (+1 node)\n") {
		t.Errorf("Steps at depth 1:\n%s", got)
	}
}

func TestResolve(t *testing.T) {
	for _, tc := range []struct {
		file, path string
		kind       string
		line       int
		err        string
	}{
		{"plan.md", "", "document", 1, ""},
		{"plan.md", "Plan.Steps.'4 Draft the reply'", "section", 20, ""},
		{"plan.md", "Plan.Steps.'4. Draft the reply'", "section", 20, ""},
		{"plan.md", `Plan."Steps"."1 Parse"`, "section", 11, ""},
		{"plan.md", "'4 Draft the reply'", "section", 20, ""},            // a unique heading
		{"plan.md", "Steps.'1 Parse'.:code", "code", 15, ""},             // a unique heading, then on
		{"plan.md", "'Plan.Steps.4 Draft the reply'", "section", 20, ""}, // poly-lsp-mcp's form
		{"plan.md", "Plan.Notes[2]", "section", 28, ""},
		{"plan.md", ":front-matter.title", "string", 2, ""},
		{"plan.md", ":front-matter.tags[1]", "string", 3, ""},
		{"plan.md", "Plan.Notes", "", 0, "2 sections named Notes: Notes[1] (line 24), Notes[2] (line 28)"},
		{"plan.md", "Notes", "", 0, "no section Notes under the document"},
		{"plan.md", "Plan.Nope", "", 0, "no section Nope under Plan (it has Steps, Notes[1], Notes[2])"},
		{"plan.md", "Plan.Notes[3]", "", 0, "no [3]"},
		{"a.json", "items[1].name", "string", 5, ""},
		{"a.json", "items[-1].n", "number", 5, ""},
		{"a.json", "items[2]", "", 0, "items has 2 items; no [2]"},
		{"a.json", "name[0]", "", 0, "name is a string, not an array"},
		{"a.json", "nope", "", 0, "no key nope in the document (it has name, items, empty, list)"},
		{"c.yaml", "list[1].v", "number", 6, ""},
		{"c.yaml", "map.flow.b[0]", "number", 11, ""},
		{"d.toml", "server.tls.on", "bool", 9, ""},
		{"d.toml", "a.b", "integer", 2, ""},
		{"d.toml", "items[1].arr", "array", 15, ""},
		{"d.toml", "'server'.\"port\"", "integer", 6, ""},
		{"a.json", "items.[", "", 0, "a [ with no ]"},
		{"a.json", "'items", "", 0, "a quote that is not closed"},
	} {
		d := parse(t, tc.file)
		n, err := d.Resolve(tc.path)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s#%s: err %v, want %q", tc.file, tc.path, err, tc.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s#%s: %v", tc.file, tc.path, err)
			continue
		}
		if n.Kind != tc.kind || n.Line != tc.line {
			t.Errorf("%s#%s: %s at line %d, want %s at %d", tc.file, tc.path, n.Kind, n.Line, tc.kind, tc.line)
		}
	}
}

// Every address an outline gives resolves to its node.
func TestAddressRoundTrip(t *testing.T) {
	for name := range docs {
		d := parse(t, name)
		var visit func(n *Node)
		visit = func(n *Node) {
			for _, c := range n.Children {
				got, err := d.Resolve(PathOf(c))
				if err != nil || got != c {
					t.Errorf("%s#%s: %v (got %p, want %p)", name, PathOf(c), err, got, c)
				}
				visit(c)
			}
		}
		visit(d.Root)
	}
}

// Replacing any node with its own text changes nothing.
func TestReplaceWithOwnTextIsIdentity(t *testing.T) {
	for name, src := range docs {
		d := parse(t, name)
		var visit func(n *Node)
		visit = func(n *Node) {
			for _, c := range n.Children {
				visit(c)
				if c.NoRange != "" {
					continue
				}
				out, err := d.Apply(c, Edit{Op: OpReplace, Text: src[c.Start:c.End]})
				if err != nil {
					t.Errorf("%s#%s: %v", name, PathOf(c), err)
					continue
				}
				if string(out) != src {
					t.Errorf("%s#%s: replaced with itself:\n%s", name, PathOf(c), out)
				}
			}
		}
		visit(d.Root)
	}
}

func TestEdit(t *testing.T) {
	for _, tc := range []struct {
		name, file, path string
		edit             Edit
		want             string // the whole file after, or a substring of the error
		err              bool
	}{
		// Markdown.
		{"md replace", "plan.md", "Plan.Steps.'4 Draft the reply'", Edit{Text: "### 4. Draft it\n\nNew."},
			strings.Replace(mdDoc, "### 4. Draft the reply\n\nText.\n\n", "### 4. Draft it\n\nNew.\n", 1), false},
		{"md old/new", "plan.md", "Plan.Notes[2]", Edit{OldText: "y", NewText: "why"},
			strings.Replace(mdDoc, "\ny\n", "\nwhy\n", 1), false},
		{"md old/new missing", "plan.md", "Plan.Notes[1]", Edit{OldText: "zzz", NewText: "x"}, "old_text is not in Plan.Notes[1]", true},
		{"md old/new ambiguous", "plan.md", "Plan", Edit{OldText: "Notes", NewText: "x"}, "old_text is in Plan 2 times", true},
		{"md delete", "plan.md", "Plan.Notes[1]", Edit{Op: OpDelete},
			strings.Replace(mdDoc, "## Notes\n\nx\n\n", "", 1), false},
		{"md before", "plan.md", "Plan.Notes[1]", Edit{Op: OpBefore, Text: "## Risks\n\nnone\n"},
			strings.Replace(mdDoc, "## Notes\n\nx\n", "## Risks\n\nnone\n## Notes\n\nx\n", 1), false},
		{"md after", "plan.md", "Plan.Steps.'1 Parse'", Edit{Op: OpAfter, Text: "### 2. Check"},
			strings.Replace(mdDoc, "### 4.", "### 2. Check\n### 4.", 1), false},
		{"md append", "plan.md", "Plan.Steps", Edit{Op: OpAppend, Text: "### 5. Send\n"},
			strings.Replace(mdDoc, "Text.\n\n", "Text.\n\n### 5. Send\n", 1), false},
		{"md append to the document", "plan.md", "", Edit{Op: OpAppend, Text: "# End"}, mdDoc + "# End\n", false},
		{"md code replace", "plan.md", "Steps.'1 Parse'.:code", Edit{OldText: "Println(1)", NewText: "Println(2)"},
			strings.Replace(mdDoc, "Println(1)", "Println(2)", 1), false},
		{"md front matter key", "plan.md", ":front-matter.title", Edit{Text: "title: Done"},
			strings.Replace(mdDoc, "title: Plan", "title: Done", 1), false},
		{"md front matter append", "plan.md", ":front-matter", Edit{Op: OpAppend, Text: "owner: me"},
			strings.Replace(mdDoc, "tags: [a, b]\n", "tags: [a, b]\nowner: me\n", 1), false},
		{"md append to code", "plan.md", "Steps.'1 Parse'.:code", Edit{Op: OpAppend, Text: "x"}, "only a section or the document takes a child", true},
		{"md delete the document", "plan.md", "", Edit{Op: OpDelete}, "cannot be deleted", true},

		// JSON.
		{"json replace", "a.json", "name", Edit{Text: `"name": "y"`}, strings.Replace(jsonDoc, `"name": "x"`, `"name": "y"`, 1), false},
		{"json old/new", "a.json", "items[1]", Edit{OldText: "2", NewText: "3"}, strings.Replace(jsonDoc, `"n": 2`, `"n": 3`, 1), false},
		{"json delete first", "a.json", "name", Edit{Op: OpDelete}, strings.Replace(jsonDoc, "\"name\": \"x\",\n  ", "", 1), false},
		{"json delete last", "a.json", "list", Edit{Op: OpDelete}, strings.Replace(jsonDoc, ",\n  \"list\": [1]", "", 1), false},
		{"json delete only", "a.json", "list[0]", Edit{Op: OpDelete}, strings.Replace(jsonDoc, "[1]", "[]", 1), false},
		{"json delete inline", "a.json", "items[1].name", Edit{Op: OpDelete}, strings.Replace(jsonDoc, `{"name": "b", "n": 2}`, `{"n": 2}`, 1), false},
		{"json before", "a.json", "items[0]", Edit{Op: OpBefore, Text: `{"name": "z"}`},
			strings.Replace(jsonDoc, "[\n    {\"name\": \"a\"}", "[\n    {\"name\": \"z\"},\n    {\"name\": \"a\"}", 1), false},
		{"json after last", "a.json", "items[1]", Edit{Op: OpAfter, Text: `3`},
			strings.Replace(jsonDoc, `{"name": "b", "n": 2}`, "{\"name\": \"b\", \"n\": 2},\n    3", 1), false},
		{"json append", "a.json", "", Edit{Op: OpAppend, Text: `"more": true`},
			strings.Replace(jsonDoc, "\"list\": [1]\n", "\"list\": [1],\n  \"more\": true\n", 1), false},
		{"json append to empty", "a.json", "empty", Edit{Op: OpAppend, Text: `"k": 1`}, strings.Replace(jsonDoc, "{}", `{"k": 1}`, 1), false},
		{"json append to a scalar", "a.json", "name", Edit{Op: OpAppend, Text: `1`}, "only an object or array takes a child", true},

		// YAML.
		{"yaml replace keeps the comment around", "c.yaml", "name", Edit{Text: "name: y # new"},
			strings.Replace(yamlDoc, "name: x # trailing", "name: y # new", 1), false},
		{"yaml replace reindents", "c.yaml", "map.k", Edit{Text: "k:\n  deep: 1"},
			strings.Replace(yamlDoc, "  k: v\n", "  k:\n    deep: 1\n", 1), false},
		{"yaml replace an item", "c.yaml", "list[0]", Edit{Text: "- z"}, strings.Replace(yamlDoc, "  - a\n", "  - z\n", 1), false},
		{"yaml replace a key after a dash", "c.yaml", "list[1].name", Edit{Text: "name: c"}, strings.Replace(yamlDoc, "- name: b", "- name: c", 1), false},
		{"yaml delete", "c.yaml", "map.k", Edit{Op: OpDelete}, strings.Replace(yamlDoc, "  k: v\n", "", 1), false},
		{"yaml delete a key after a dash", "c.yaml", "list[1].name", Edit{Op: OpDelete}, strings.Replace(yamlDoc, "  - name: b\n    v: 1\n", "  - v: 1\n", 1), false},
		{"yaml delete an item", "c.yaml", "list[1]", Edit{Op: OpDelete}, strings.Replace(yamlDoc, "  - name: b\n    v: 1\n", "", 1), false},
		{"yaml delete keeps the head comment", "c.yaml", "map", Edit{Op: OpDelete},
			strings.Replace(yamlDoc, "map:\n  k: v\n  flow: {a: 1, b: [2]}\n", "", 1), false},
		{"yaml before", "c.yaml", "map.flow", Edit{Op: OpBefore, Text: "j: 1"}, strings.Replace(yamlDoc, "  flow:", "  j: 1\n  flow:", 1), false},
		{"yaml before a key after a dash", "c.yaml", "list[1].name", Edit{Op: OpBefore, Text: "id: 7"},
			strings.Replace(yamlDoc, "  - name: b\n", "  - id: 7\n    name: b\n", 1), false},
		{"yaml after", "c.yaml", "list[0]", Edit{Op: OpAfter, Text: "- a2"}, strings.Replace(yamlDoc, "  - a\n", "  - a\n  - a2\n", 1), false},
		{"yaml append", "c.yaml", "list[1]", Edit{Op: OpAppend, Text: "w: 2"}, strings.Replace(yamlDoc, "    v: 1\n", "    v: 1\n    w: 2\n", 1), false},
		{"yaml append to the root", "c.yaml", "", Edit{Op: OpAppend, Text: "end: true"}, yamlDoc + "end: true\n", false},
		{"yaml flow member", "c.yaml", "map.flow.a", Edit{Text: "a: 2"}, "inside a flow mapping", true},
		{"yaml block scalar", "c.yaml", "block", Edit{OldText: "line1", NewText: "line one"}, strings.Replace(yamlDoc, "line1", "line one", 1), false},

		// TOML.
		{"toml replace", "d.toml", "server.port", Edit{Text: "port = 81"}, strings.Replace(tomlDoc, "port = 80 # p", "port = 81", 1), false},
		{"toml delete a key", "d.toml", "server.port", Edit{Op: OpDelete}, strings.Replace(tomlDoc, "port = 80 # p\n", "", 1), false},
		{"toml delete a table", "d.toml", "server.tls", Edit{Op: OpDelete}, strings.Replace(tomlDoc, "[server.tls]\non = true\n\n", "", 1), false},
		{"toml delete an array table", "d.toml", "items[0]", Edit{Op: OpDelete}, strings.Replace(tomlDoc, "[[items]]\nn = 1\n", "", 1), false},
		{"toml append to a table", "d.toml", "server", Edit{Op: OpAppend, Text: "host = \"h\""},
			strings.Replace(tomlDoc, "port = 80 # p\n", "port = 80 # p\nhost = \"h\"\n", 1), false},
		{"toml append to the root", "d.toml", "", Edit{Op: OpAppend, Text: "v = 2"}, strings.Replace(tomlDoc, "a.b = 1\n", "a.b = 1\nv = 2\n", 1), false},
		{"toml append to an array of tables", "d.toml", "items", Edit{Op: OpAppend, Text: "[[items]]\nn = 3"}, tomlDoc + "[[items]]\nn = 3\n", false},
		{"toml before", "d.toml", "items[1].arr", Edit{Op: OpBefore, Text: "m = 0"}, strings.Replace(tomlDoc, "arr =", "m = 0\narr =", 1), false},
		{"toml implied table", "d.toml", "a", Edit{Op: OpAppend, Text: "c = 1"}, "a table implied by dotted keys", true},
		{"toml inline", "d.toml", "items[1].arr[0]", Edit{Text: "5"}, "inside an array value", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := parse(t, tc.file)
			n, err := d.Resolve(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			out, err := d.Apply(n, tc.edit)
			if tc.err {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("err %v, want %q", err, tc.want)
				}
				return
			}
			if err != nil {
				if tc.want == "" {
					return
				}
				t.Fatal(err)
			}
			if tc.want == "" {
				t.Fatalf("no error, want one; got\n%s", out)
			}
			if string(out) != tc.want {
				t.Errorf("got\n%s\nwant\n%s", out, tc.want)
			}
			if _, err := ParseAs(d.Format, tc.file, out); err != nil {
				t.Errorf("the result does not parse: %v", err)
			}
		})
	}
}

// writeFile puts a file under dir.
func writeFile(t *testing.T, dir, name, src string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func newDocs(t *testing.T) (*Docs, string) {
	t.Helper()
	dir := t.TempDir()
	for name, src := range docs {
		writeFile(t, dir, name, src)
	}
	d, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	return d, dir
}

func unchanged(t *testing.T, dir, name string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != docs[name] {
		t.Errorf("%s changed:\n%s", name, b)
	}
}

func TestBrokenEditRefused(t *testing.T) {
	d, dir := newDocs(t)
	for _, tc := range []struct {
		address, text, want string
	}{
		{"a.json#name", `"name": `, "not valid JSON: line 2: invalid character ','"},
		{"c.yaml#map.k", "k: [unclosed", "not valid YAML: line 9: did not find expected"},
		{"d.toml#server.port", "port = ", "not valid TOML: line 6"},
		{"d.toml#server.port", "title = 1\nport = 2", ""}, // valid
		{"plan.md#:front-matter.title", "title: [x", "not valid YAML front matter: line"},
		{"plan.md#Plan.Notes[2]", "## Notes\n```\nnever closed\n", "never closed"},
	} {
		file, _ := SplitAddress(tc.address)
		before, _ := os.ReadFile(filepath.Join(dir, file))
		out, err := d.Edit(EditArgs{Address: tc.address, Edit: Edit{Text: tc.text}})
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: %v", tc.address, err)
			}
			_ = os.WriteFile(filepath.Join(dir, file), before, 0o644)
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "The file is unchanged") {
			t.Errorf("%s: %v (out %q), want %q", tc.address, err, out, tc.want)
		}
		unchanged(t, dir, file)
	}
}

// A read of one address returns that node whole and no other part of the
// file: the header names the address, the kind and the lines, the text is
// the node's bytes, and a neighbouring node's text is not in the answer.
func TestRead(t *testing.T) {
	d, _ := newDocs(t)
	for _, tc := range []struct{ address, kind, lines, want, not string }{
		{"plan.md#Plan.Steps.'4 Draft the reply'", "section", "L20-23",
			"### 4. Draft the reply\n\nText.\n\n", "### 1. Parse"},
		{"a.json#items[1].n", "number", "L5", `"n": 2`, `"name": "a"`},
		{"c.yaml#map", "object", "L9-11", "map:\n  k: v\n  flow: {a: 1, b: [2]}\n", "name: x"},
		{"d.toml#server", "table", "L5-7", "[server]\nport = 80 # p\n\n", `title = "x"`},
	} {
		got, err := d.Read(tc.address)
		if err != nil {
			t.Errorf("%s: %v", tc.address, err)
			continue
		}
		header, text, _ := strings.Cut(got, "\n")
		if !strings.Contains(header, tc.address+"  "+tc.kind+"  "+tc.lines) {
			t.Errorf("%s: header %q", tc.address, header)
		}
		if text != tc.want {
			t.Errorf("%s: text %q, want %q", tc.address, text, tc.want)
		}
		if strings.Contains(text, tc.not) {
			t.Errorf("%s: the read holds %q too:\n%s", tc.address, tc.not, text)
		}
	}
	// An address that is not there is refused, and reads nothing.
	if _, err := d.Read("plan.md#Plan.Nope"); err == nil || !strings.Contains(err.Error(), "no section Nope") {
		t.Errorf("plan.md#Plan.Nope: %v", err)
	}
}

func TestEditWritesAndReportsBase(t *testing.T) {
	d, dir := newDocs(t)
	out, err := d.Outline("c.yaml", 1)
	if err != nil {
		t.Fatal(err)
	}
	base := Hash([]byte(yamlDoc))
	if !strings.Contains(out, "base "+base) {
		t.Fatalf("outline has no base %s:\n%s", base, out)
	}
	got, err := d.Edit(EditArgs{Address: "c.yaml#map.k", Edit: Edit{Text: "k: w"}, Base: base})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(yamlDoc, "k: v", "k: w", 1)
	if got != "edited c.yaml#map.k: now lines 10-10; base "+Hash([]byte(want)) {
		t.Errorf("got %q", got)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "c.yaml"))
	if string(b) != want {
		t.Errorf("file:\n%s", b)
	}
	// The old base is stale now: refused, with the outline as it is.
	_, err = d.Edit(EditArgs{Address: "c.yaml#map.k", Edit: Edit{Text: "k: x"}, Base: base})
	if !errors.Is(err, ErrChanged) || !strings.Contains(err.Error(), "#map  object") {
		t.Errorf("stale base: %v", err)
	}
	r, err := d.Read("c.yaml#map")
	if err != nil {
		t.Fatal(err)
	}
	if r != "c.yaml#map  object  L9-11  base "+Hash([]byte(want))+"\nmap:\n  k: w\n  flow: {a: 1, b: [2]}\n" {
		t.Errorf("read: %q", r)
	}
}

// A file changed between the read and the write is refused.
func TestConcurrentChangeRefused(t *testing.T) {
	d, dir := newDocs(t)
	p := filepath.Join(dir, "a.json")
	other := strings.Replace(jsonDoc, `"x"`, `"other"`, 1)
	d.Register(func(string) bool { return true }, ValidatorFunc(func(string, []byte, []byte) []Problem {
		_ = os.WriteFile(p, []byte(other), 0o644) // another writer, mid-edit
		return nil
	}))
	_, err := d.Edit(EditArgs{Address: "a.json#list", Edit: Edit{Op: OpDelete}})
	if !errors.Is(err, ErrChanged) || !strings.Contains(err.Error(), "#name  string  L2  \"other\"") {
		t.Fatalf("err %v", err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != other {
		t.Errorf("file:\n%s", b)
	}
}

func TestValidatorRefuses(t *testing.T) {
	d, dir := newDocs(t)
	var saw [2]string
	d.Register(func(p string) bool { return strings.HasSuffix(p, ".toml") }, ValidatorFunc(func(p string, old, new []byte) []Problem {
		saw = [2]string{string(old), string(new)}
		if strings.Contains(string(new), "port = 0") {
			return []Problem{{Line: 6, Msg: "port 0 is not a port"}}
		}
		return nil
	}))
	_, err := d.Edit(EditArgs{Address: "d.toml#server.port", Edit: Edit{Text: "port = 0"}})
	if err == nil || !strings.Contains(err.Error(), "refused by d.toml's validator: line 6: port 0 is not a port. The file is unchanged") {
		t.Fatalf("err %v", err)
	}
	unchanged(t, dir, "d.toml")
	if saw[0] != tomlDoc || !strings.Contains(saw[1], "port = 0\n") {
		t.Errorf("the validator saw %q", saw)
	}
	// Another file is not its.
	if _, err := d.Edit(EditArgs{Address: "c.yaml#name", Edit: Edit{Text: "name: port = 0"}}); err != nil {
		t.Errorf("c.yaml: %v", err)
	}
}

func TestRootConfinement(t *testing.T) {
	d, dir := newDocs(t)
	outside := t.TempDir()
	secret := writeFile(t, outside, "secret.json", `{"k": 1}`)
	plan := writeFile(t, outside, "s.plan/plan.md", "# Plan\n")
	if err := os.Symlink(secret, filepath.Join(dir, "link.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "a.json"), filepath.Join(dir, "inside.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{secret, "../" + filepath.Base(outside) + "/secret.json", "link.json", "out/secret.json", plan, "sub/../../x.json"} {
		if _, err := d.Read(f); !errors.Is(err, ErrOutside) {
			t.Errorf("read %s: %v, want outside", f, err)
		}
		if _, err := d.Edit(EditArgs{Address: f + "#k", Edit: Edit{Text: `"k": 2`}}); !errors.Is(err, ErrOutside) {
			t.Errorf("edit %s: %v, want outside", f, err)
		}
	}
	if b, _ := os.ReadFile(secret); string(b) != `{"k": 1}` {
		t.Errorf("secret changed: %s", b)
	}
	if _, err := d.Read("inside.json#name"); err != nil {
		t.Errorf("a link inside the root: %v", err)
	}
	if _, err := d.Read(filepath.Join(dir, "a.json") + "#name"); err != nil {
		t.Errorf("an absolute path inside the root: %v", err)
	}
	// An allowed file, by name and by path.
	if _, err := d.Allow("$DUN_PLAN", plan); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Read("$DUN_PLAN#Plan"); err != nil {
		t.Errorf("$DUN_PLAN: %v", err)
	}
	if _, err := d.Read(plan); err != nil {
		t.Errorf("the plan by path: %v", err)
	}
	if _, err := d.Read("notes.txt"); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Errorf("missing: %v", err)
	}
	writeFile(t, dir, "notes.txt", "x")
	if _, err := d.Read("notes.txt"); err == nil || !strings.Contains(err.Error(), "not a structured document") {
		t.Errorf("txt: %v", err)
	}
}

// An edit keeps the file's mode and goes through a symlink to its target.
func TestEditKeepsModeAndLink(t *testing.T) {
	d, dir := newDocs(t)
	p := filepath.Join(dir, "c.yaml")
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p, filepath.Join(dir, "l.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Edit(EditArgs{Address: "l.yaml#name", Edit: Edit{Text: "name: z"}}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Lstat(filepath.Join(dir, "l.yaml"))
	if err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link: %v %v", st.Mode(), err)
	}
	st, _ = os.Stat(p)
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "name: z\n") {
		t.Errorf("file:\n%s", b)
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".structdoc-") {
			t.Errorf("left %s", e.Name())
		}
	}
}

func TestYAMLStream(t *testing.T) {
	src := "a: 1\n---\nb: 2\n---\n- x\n"
	d, err := Parse("s.yaml", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	n, err := d.Resolve("[1].b")
	if err != nil || n.Line != 3 {
		t.Fatalf("[1].b: %v %+v", err, n)
	}
	doc1, _ := d.Resolve("[1]")
	out, err := d.Apply(doc1, Edit{Op: OpDelete})
	if err != nil || string(out) != "a: 1\n---\n- x\n" {
		t.Errorf("delete [1]: %q %v", out, err)
	}
}

// Deleting any node, or putting a copy of an element or a section after
// itself, leaves a file that parses (or is refused before anything is
// made). A copy of a key is a duplicate key, which TOML and YAML refuse.
func TestEveryNodeDeleteAndCopyParse(t *testing.T) {
	for name, src := range docs {
		d := parse(t, name)
		var visit func(n *Node)
		visit = func(n *Node) {
			for _, c := range n.Children {
				visit(c)
				if c.NoRange != "" {
					continue
				}
				edits := []Edit{{Op: OpDelete}}
				if c.Index >= 0 || c.style == Markdown {
					edits = append(edits, Edit{Op: OpAfter, Text: src[c.Start:c.End]})
				}
				for _, e := range edits {
					out, err := d.Apply(c, e)
					if err != nil {
						continue
					}
					if _, err := ParseAs(d.Format, name, out); err != nil {
						t.Errorf("%s#%s %s: %v\n%s", name, PathOf(c), e.Op, err, out)
					}
				}
			}
		}
		visit(d.Root)
	}
}
