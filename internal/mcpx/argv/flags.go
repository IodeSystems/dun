// Package argv turns an MCP tool's IR (internal/mcpx/schema) into a command
// line: Parse reads flags into the call's JSON arguments, Help and
// HelpServer print the usage. Both come from the IR alone, so a static verb
// table (internal/ctl) can be served as one more schema source.
//
// Flag rules (Help prints the short form):
//
//   - scalars: --name value or --name=value. Names are the property names,
//     verbatim. Nested objects are dotted: --a.b.
//   - booleans: --x, --no-x, or --x=true|false.
//   - enums: the value must be one of the allowed ones.
//   - arrays of scalars: repeat the flag. Items other than strings may also
//     be a comma list (--ids 1,2). String items are repeat-only, because a
//     string may hold a comma. An enum whose values hold a comma is
//     repeat-only too.
//   - unions, maps, arrays of objects, Any, recursive types and nulls:
//     --name-json '<json>'. Any property also takes --name-json.
//   - the whole object: --json '<obj>' or --args-file path. Merge order,
//     later wins, objects merge key by key: file, --json, individual flags.
//   - a value of - reads stdin; stdin is read once.
//   - a property named help, json or args-file (or one that is not typable:
//     blank, control characters, a leading -) is reachable only through
//     --json; Help says so.
//   - defaults are shown in help and never sent.
//
// ParseWith and HelpWith add the forms of Options, which a static verb
// table (internal/ctl's dunctl verbs) needs: positional arguments, a
// property stdin fills, flags passed through (--session), - for _ in flag
// names, comma lists of strings. The zero Options is Parse's rules.
//
// The package has no dun imports.
package argv

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/iodesystems/dun/internal/mcpx/schema"
)

type kind int

const (
	kString kind = iota
	kInt
	kNum
	kBool
	kEnum
	kList // array of scalars or enum values
	kJSON // only --name-json
	kObject
)

// maxDepth is how many dotted levels get flags; deeper objects are --x-json.
const maxDepth = 6

type flag struct {
	name     string // full dotted name, no leading --
	path     []string
	kind     kind
	node     schema.Node // resolved
	meta     schema.Meta // description, default, … (from the declaring node)
	item     *flag       // kList: the item, as a scalar flag (kString/kInt/kNum/kBool/kEnum)
	required bool        // required, and so is every ancestor
	reqWith  string      // required inside an optional object: that object's flag name
	enum     []json.RawMessage
	commas   bool // Options.CommaStrings: a string list also takes a comma list
}

// table is every flag of a tool.
type table struct {
	flags    []*flag // schema order
	byName   map[string]*flag
	byPath   map[string]*flag // by the property path, dot-joined (flag names may differ: Options.DashNames)
	jsonOnly []string         // property names without a flag
	root     *schema.Object
	schema   *schema.Schema
	o        Options
}

func reserved(name string) bool {
	return name == "help" || name == "json" || name == "args-file"
}

// typable is whether name can be a flag name.
func typable(name string) bool {
	if name == "" || strings.HasPrefix(name, "-") || strings.Contains(name, "=") {
		return false
	}
	for _, r := range name {
		if r <= ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

func buildTable(doc schema.Doc, opts Options) *table {
	t := &table{byName: map[string]*flag{}, byPath: map[string]*flag{}, schema: doc.Input, o: opts}
	if doc.Input == nil {
		return t
	}
	root, _ := resolve(doc.Input, doc.Input.Root, map[string]bool{})
	o, ok := root.(*schema.Object)
	if !ok {
		return t
	}
	t.root = o
	t.walk(o, "", nil, true, "", 1, map[string]bool{})
	if f := t.byPath[t.o.Stdin]; f != nil && t.o.StdinOnly {
		delete(t.byName, f.name)
		t.flags = slices.DeleteFunc(t.flags, func(g *flag) bool { return g == f })
	}
	return t
}

// flagName is a property's flag name: verbatim, or with _ as - (DashNames).
func (t *table) flagName(prop string) string {
	if t.o.DashNames {
		return strings.ReplaceAll(prop, "_", "-")
	}
	return prop
}

// resolve follows Refs and nullable unions to the node a flag is made from.
// A Ref already being followed (recursion) gives nil.
func resolve(s *schema.Schema, n schema.Node, visiting map[string]bool) (schema.Node, bool) {
	for i := 0; i < 32; i++ {
		switch x := n.(type) {
		case *schema.Ref:
			if visiting[x.Name] {
				return nil, false
			}
			visiting[x.Name] = true
			n = s.Resolve(x)
			continue
		case *schema.Union:
			if v, ok := schema.Nullable(x); ok {
				n = v
				continue
			}
		}
		return n, true
	}
	return nil, false
}

func (t *table) walk(o *schema.Object, prefix string, path []string, req bool, reqWith string, depth int, visiting map[string]bool) {
	for _, p := range o.Props {
		if !typable(p.Name) || (reserved(p.Name) && prefix == "") {
			t.jsonOnly = append(t.jsonOnly, prefix+p.Name)
			continue
		}
		name := prefix + t.flagName(p.Name)
		f := &flag{name: name, path: append(append([]string{}, path...), p.Name), meta: *p.Node.Info(), commas: t.o.CommaStrings}
		f.required = req && p.Required
		if p.Required && !req {
			f.reqWith = reqWith
		}
		seen := copyVisiting(visiting)
		n, ok := resolve(t.schema, p.Node, seen)
		if r, isRef := p.Node.(*schema.Ref); isRef && f.meta.Description == "" {
			f.meta.Description = t.schema.Resolve(r).Info().Description
		}
		if f.meta.Description == "" && ok {
			f.meta.Description = n.Info().Description
		}
		if f.meta.Default == nil && ok {
			f.meta.Default = n.Info().Default
		}
		f.node = n
		if !ok {
			f.kind = kJSON
			t.add(f)
			continue
		}
		f.kind = leafKind(n)
		switch x := n.(type) {
		case *schema.Literal:
			f.enum = x.Values
		case *schema.Array:
			it := &flag{name: name, path: f.path, commas: f.commas}
			in, ok := resolve(t.schema, x.Items, copyVisiting(visiting))
			if ok {
				it.kind, it.node = leafKind(in), in
				if l, isLit := in.(*schema.Literal); isLit {
					it.enum = l.Values
				}
			}
			if !ok || it.kind > kEnum {
				f.kind = kJSON
			} else {
				f.item = it
			}
		case *schema.Object:
			if len(x.Props) == 0 || depth >= maxDepth {
				f.kind = kJSON
				break
			}
			f.kind = kObject
			t.add(f)
			w := reqWith
			if !f.required {
				w = name
				if f.reqWith != "" {
					w = f.reqWith
				}
			}
			t.walk(x, name+".", f.path, f.required, w, depth+1, seen)
			continue
		}
		t.add(f)
	}
}

func copyVisiting(m map[string]bool) map[string]bool {
	c := make(map[string]bool, len(m)+1)
	for k, v := range m {
		c[k] = v
	}
	return c
}

func leafKind(n schema.Node) kind {
	switch x := n.(type) {
	case *schema.Scalar:
		switch x.Type {
		case schema.String:
			return kString
		case schema.Integer:
			return kInt
		case schema.Number:
			return kNum
		case schema.Boolean:
			return kBool
		}
	case *schema.Literal:
		return kEnum
	case *schema.Array:
		return kList
	case *schema.Object:
		return kObject
	}
	return kJSON
}

func (t *table) add(f *flag) {
	if _, dup := t.byName[f.name]; dup {
		t.jsonOnly = append(t.jsonOnly, strings.Join(f.path, "."))
		return
	}
	t.flags = append(t.flags, f)
	t.byName[f.name] = f
	t.byPath[strings.Join(f.path, ".")] = f
}

// literalText is how a user writes an enum value: strings bare, others as JSON.
func literalText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// listSplits is whether a single value of a list flag is a comma list.
func (f *flag) listSplits() bool {
	it := f.item
	switch it.kind {
	case kString:
		return it.commas
	case kEnum:
		for _, v := range it.enum {
			if strings.Contains(literalText(v), ",") {
				return false
			}
		}
	}
	return true
}
