package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Parse turns one JSON Schema into the IR.
//
// v1 support: type string|number|integer|boolean|null and type arrays
// (["string", "null"] → a nullable union), OpenAPI "nullable": true,
// enum/const (Literal), objects with properties/required/additionalProperties
// (additionalProperties alone → Map), propertyNames, arrays with items,
// anyOf/oneOf (Union; sibling keywords are distributed into each variant),
// local $ref (#, #/$defs/…, #/definitions/…, any local JSON pointer) with
// cycles as named types, and allOf merged into one schema. Numeric, length,
// item-count and property-count bounds and RE2-compatible patterns are kept.
//
// Fallback to Any(reason) and a Warning: prefixItems and tuple items,
// patternProperties, if/then/else, not, dependentRequired/dependentSchemas/
// dependencies, contains, unevaluated*, $dynamicRef/$recursiveRef, remote and
// anchor $refs, and allOf members that disagree. Keywords outside the JSON
// Schema validation vocabulary are annotations and are ignored.
func Parse(raw json.RawMessage) (*Schema, []Warning) {
	p := &parser{root: raw, defs: map[string]Node{}, names: map[string]string{}, taken: map[string]bool{}}
	root := p.parse(raw, "#")
	for k, v := range p.defs {
		if v == nil { // only when a def's parse never finished; cannot happen, but keep Defs total
			p.defs[k] = &Any{Reason: "unresolved $ref " + k}
		}
	}
	return &Schema{Root: root, Defs: p.defs}, p.warns
}

type parser struct {
	root  json.RawMessage
	defs  map[string]Node   // def name → node; nil while being parsed
	names map[string]string // JSON pointer → def name
	taken map[string]bool
	warns []Warning
}

type rawMap = map[string]json.RawMessage

// Keywords that change what validates. A key outside this set (and outside
// the unsupported sets) is an annotation.
var shapeKeys = map[string]bool{
	"type": true, "enum": true, "const": true, "nullable": true,
	"properties": true, "required": true, "additionalProperties": true, "propertyNames": true,
	"minProperties": true, "maxProperties": true,
	"items": true, "minItems": true, "maxItems": true, "uniqueItems": true,
	"minimum": true, "maximum": true, "exclusiveMinimum": true, "exclusiveMaximum": true, "multipleOf": true,
	"minLength": true, "maxLength": true, "pattern": true,
	"anyOf": true, "oneOf": true, "allOf": true, "$ref": true,
}

// Unsupported validation keywords that apply to any type.
var genericUnsupported = []string{"not", "if", "then", "else", "$dynamicRef", "$recursiveRef"}

// Unsupported validation keywords per instance type.
var typedUnsupported = map[string][]string{
	"array":  {"prefixItems", "additionalItems", "contains", "minContains", "maxContains", "unevaluatedItems"},
	"object": {"patternProperties", "dependentRequired", "dependentSchemas", "dependencies", "unevaluatedProperties"},
}

func init() {
	for _, k := range genericUnsupported {
		shapeKeys[k] = true
	}
	for _, ks := range typedUnsupported {
		for _, k := range ks {
			shapeKeys[k] = true
		}
	}
}

// Keyword families used to infer a missing "type".
var families = []struct {
	typ  string
	keys []string
}{
	{"object", []string{"properties", "required", "additionalProperties", "propertyNames", "minProperties", "maxProperties",
		"patternProperties", "dependentRequired", "dependentSchemas", "dependencies", "unevaluatedProperties"}},
	{"array", []string{"items", "minItems", "maxItems", "uniqueItems", "prefixItems", "additionalItems",
		"contains", "minContains", "maxContains", "unevaluatedItems"}},
	{"string", []string{"minLength", "maxLength", "pattern"}},
	{"number", []string{"minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf"}},
}

func (p *parser) warn(path, reason string) {
	p.warns = append(p.warns, Warning{Path: path, Reason: reason})
}

func (p *parser) fallback(path string, meta Meta, reason string) Node {
	p.warn(path, reason)
	return &Any{Meta: meta, Reason: reason}
}

func (p *parser) parse(raw json.RawMessage, path string) Node {
	raw = bytes.TrimSpace(raw)
	switch string(raw) {
	case "true":
		return &Any{}
	case "false":
		return p.fallback(path, Meta{}, "false schema (no value is valid)")
	}
	var m rawMap
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return p.fallback(path, Meta{}, "schema is not an object or boolean")
	}
	return p.parseMap(m, path)
}

func (p *parser) parseMap(m rawMap, path string) Node {
	meta := readMeta(m)
	for _, k := range genericUnsupported {
		if _, ok := m[k]; ok {
			return p.fallback(path, meta, k+" is not supported")
		}
	}
	if ref, ok := m["$ref"]; ok {
		rest := shapeOnly(m, "$ref")
		if len(rest) == 0 {
			return p.ref(ref, meta, path)
		}
		// $ref with validating siblings (2019-09+): both apply.
		return p.allOf([]json.RawMessage{mustJSON(rawMap{"$ref": ref}), mustJSON(rest)}, meta, path)
	}
	if all, ok := m["allOf"]; ok {
		var members []json.RawMessage
		if err := json.Unmarshal(all, &members); err != nil {
			return p.fallback(path, meta, "allOf is not an array")
		}
		if rest := shapeOnly(m, "allOf"); len(rest) > 0 {
			members = append(members, mustJSON(rest))
		}
		return p.allOf(members, meta, path)
	}
	if c, ok := m["const"]; ok {
		return &Literal{Meta: meta, Values: []json.RawMessage{compact(c)}}
	}
	if e, ok := m["enum"]; ok {
		var vals []json.RawMessage
		if err := json.Unmarshal(e, &vals); err != nil {
			return p.fallback(path, meta, "enum is not an array")
		}
		for i := range vals {
			vals[i] = compact(vals[i])
		}
		return &Literal{Meta: meta, Values: vals}
	}
	_, anyOf := m["anyOf"]
	_, one := m["oneOf"]
	if anyOf && one {
		return p.fallback(path, meta, "anyOf and oneOf together are not supported")
	}
	if anyOf || one {
		return p.union(m, meta, path, one)
	}

	types, err := typeList(m)
	if err != nil {
		return p.fallback(path, meta, err.Error())
	}
	var n Node
	switch len(types) {
	case 0:
		var fams []string
		for _, f := range families {
			for _, k := range f.keys {
				if _, ok := m[k]; ok {
					fams = append(fams, f.typ)
					break
				}
			}
		}
		switch len(fams) {
		case 0:
			n = &Any{}
		case 1:
			n = p.typed(m, fams[0], path)
		default:
			return p.fallback(path, meta, "keywords for several types ("+strings.Join(fams, ", ")+") and no type")
		}
		*n.Info() = meta
	case 1:
		n = p.typed(m, types[0], path)
		*n.Info() = meta
	default:
		u := &Union{Meta: meta}
		for _, t := range types {
			u.Variants = append(u.Variants, p.typed(m, t, path))
		}
		n = u
	}
	if b, _ := strconv.ParseBool(string(m["nullable"])); b && !hasType(types, "null") {
		inner := n
		meta := *inner.Info()
		*inner.Info() = Meta{}
		n = &Union{Meta: meta, Variants: []Node{inner, &Scalar{Type: Null}}}
	}
	return n
}

func hasType(ts []string, t string) bool {
	for _, x := range ts {
		if x == t {
			return true
		}
	}
	return false
}

func typeList(m rawMap) ([]string, error) {
	t, ok := m["type"]
	if !ok {
		return nil, nil
	}
	var one string
	if json.Unmarshal(t, &one) == nil {
		return []string{one}, nil
	}
	var many []string
	if json.Unmarshal(t, &many) == nil {
		return many, nil
	}
	return nil, fmt.Errorf("type is neither a string nor an array of strings")
}

// union parses anyOf/oneOf. Validating siblings (type, properties, …) are
// merged into each variant: A ∧ (B ∨ C) = (A ∧ B) ∨ (A ∧ C).
func (p *parser) union(m rawMap, meta Meta, path string, oneOf bool) Node {
	key := "anyOf"
	if oneOf {
		key = "oneOf"
	}
	var vs []json.RawMessage
	if err := json.Unmarshal(m[key], &vs); err != nil {
		return p.fallback(path, meta, key+" is not an array")
	}
	base := shapeOnly(m, key)
	u := &Union{Meta: meta, OneOf: oneOf}
	for i, v := range vs {
		vpath := fmt.Sprintf("%s/%s/%d", path, key, i)
		if len(base) == 0 {
			u.Variants = append(u.Variants, p.parse(v, vpath))
			continue
		}
		merged, why := p.merge([]json.RawMessage{mustJSON(base), v}, 0)
		if why != "" {
			return p.fallback(path, meta, key+" with sibling keywords: "+why)
		}
		u.Variants = append(u.Variants, p.parseMap(merged, vpath))
	}
	if len(u.Variants) == 0 {
		return p.fallback(path, meta, key+" is empty")
	}
	return u
}

// allOf merges members into one schema and parses it. outer is the meta of
// the schema holding allOf; its non-empty fields win.
func (p *parser) allOf(members []json.RawMessage, outer Meta, path string) Node {
	// allOf: [{$ref}] with only annotations around it keeps the named type.
	if len(members) == 1 {
		var m rawMap
		if json.Unmarshal(members[0], &m) == nil && len(m) == 1 && m["$ref"] != nil {
			return p.ref(m["$ref"], outer, path)
		}
	}
	merged, why := p.merge(members, 0)
	if why != "" {
		return p.fallback(path, outer, "allOf: "+why)
	}
	n := p.parseMap(merged, path)
	overlay(n.Info(), outer)
	return n
}

func overlay(dst *Meta, src Meta) {
	if src.Title != "" {
		dst.Title = src.Title
	}
	if src.Description != "" {
		dst.Description = src.Description
	}
	if src.Default != nil {
		dst.Default = src.Default
	}
	if src.Examples != nil {
		dst.Examples = src.Examples
	}
	if src.Deprecated {
		dst.Deprecated = true
	}
	if src.Format != "" {
		dst.Format = src.Format
	}
}

func (p *parser) ref(raw json.RawMessage, meta Meta, path string) Node {
	var ref string
	if err := json.Unmarshal(raw, &ref); err != nil {
		return p.fallback(path, meta, "$ref is not a string")
	}
	if !strings.HasPrefix(ref, "#") {
		return p.fallback(path, meta, "remote $ref "+strconv.Quote(ref)+" is not supported")
	}
	ptr, err := url.PathUnescape(ref[1:])
	if err != nil {
		return p.fallback(path, meta, "bad $ref "+strconv.Quote(ref))
	}
	if ptr != "" && !strings.HasPrefix(ptr, "/") {
		return p.fallback(path, meta, "anchor $ref "+strconv.Quote(ref)+" is not supported")
	}
	if name, ok := p.names[ptr]; ok {
		return &Ref{Meta: meta, Name: name}
	}
	target, ok := lookup(p.root, ptr)
	if !ok {
		return p.fallback(path, meta, "unresolved $ref "+strconv.Quote(ref))
	}
	name := p.defName(ptr)
	p.defs[name] = nil // in progress: a $ref back to it is a cycle, and fine
	p.defs[name] = p.parse(target, "#"+ptr)
	return &Ref{Meta: meta, Name: name}
}

func (p *parser) defName(ptr string) string {
	segs := splitPointer(ptr)
	var base string
	switch {
	case len(segs) == 0:
		base = "Root"
	case len(segs) == 2 && (segs[0] == "$defs" || segs[0] == "definitions"):
		base = segs[1]
	default:
		base = strings.Join(segs, "_")
	}
	name := base
	for i := 2; p.taken[name]; i++ {
		name = base + "_" + strconv.Itoa(i)
	}
	p.taken[name] = true
	p.names[ptr] = name
	return name
}

func splitPointer(ptr string) []string {
	if ptr == "" {
		return nil
	}
	segs := strings.Split(ptr[1:], "/")
	for i, s := range segs {
		segs[i] = strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
	}
	return segs
}

func lookup(root json.RawMessage, ptr string) (json.RawMessage, bool) {
	cur := root
	for _, seg := range splitPointer(ptr) {
		var m rawMap
		if json.Unmarshal(cur, &m) == nil && m != nil {
			v, ok := m[seg]
			if !ok {
				return nil, false
			}
			cur = v
			continue
		}
		var a []json.RawMessage
		if json.Unmarshal(cur, &a) != nil {
			return nil, false
		}
		i, err := strconv.Atoi(seg)
		if err != nil || i < 0 || i >= len(a) {
			return nil, false
		}
		cur = a[i]
	}
	return cur, true
}

// typed parses the keywords of m that apply to one instance type.
func (p *parser) typed(m rawMap, t, path string) Node {
	for _, k := range typedUnsupported[t] {
		if _, ok := m[k]; ok {
			return p.fallback(path, Meta{}, k+" is not supported")
		}
	}
	switch t {
	case "string":
		s := &Scalar{Type: String, MinLength: intKey(m, "minLength"), MaxLength: intKey(m, "maxLength")}
		if pat, ok := m["pattern"]; ok {
			var re string
			if json.Unmarshal(pat, &re) == nil {
				if _, err := regexp.Compile(re); err == nil {
					s.Pattern = re
				} else {
					p.warn(path, "pattern "+strconv.Quote(re)+" is not RE2; not checked")
				}
			}
		}
		return s
	case "number", "integer":
		s := &Scalar{Type: ScalarType(t), Minimum: numKey(m, "minimum"), Maximum: numKey(m, "maximum"), MultipleOf: numKey(m, "multipleOf")}
		s.ExclusiveMinimum, s.Minimum = exclusive(m, "exclusiveMinimum", s.Minimum)
		s.ExclusiveMaximum, s.Maximum = exclusive(m, "exclusiveMaximum", s.Maximum)
		return s
	case "boolean", "null":
		return &Scalar{Type: ScalarType(t)}
	case "array":
		a := &Array{MinItems: intKey(m, "minItems"), MaxItems: intKey(m, "maxItems")}
		a.UniqueItems, _ = strconv.ParseBool(string(m["uniqueItems"]))
		items, ok := m["items"]
		switch {
		case !ok:
			a.Items = &Any{}
		case bytes.HasPrefix(bytes.TrimSpace(items), []byte("[")):
			return p.fallback(path, Meta{}, "tuple items (items as an array) are not supported")
		default:
			a.Items = p.parse(items, path+"/items")
		}
		return a
	case "object":
		return p.object(m, path)
	}
	return p.fallback(path, Meta{}, "unknown type "+strconv.Quote(t))
}

func (p *parser) object(m rawMap, path string) Node {
	o := &Object{MinProperties: intKey(m, "minProperties"), MaxProperties: intKey(m, "maxProperties")}
	if props, ok := m["properties"]; ok {
		keys, vals, err := orderedObject(props)
		if err != nil {
			return p.fallback(path, Meta{}, "properties is not an object")
		}
		for _, k := range keys {
			o.Props = append(o.Props, Prop{Name: k, Node: p.parse(vals[k], path+"/properties/"+escapePointer(k))})
		}
	}
	var req []string
	if r, ok := m["required"]; ok && json.Unmarshal(r, &req) != nil {
		p.warn(path, "required is not an array of strings; ignored")
		req = nil
	}
	var keys Node
	if pn, ok := m["propertyNames"]; ok {
		keys = p.parse(pn, path+"/propertyNames")
		if a, isAny := keys.(*Any); isAny && a.Reason == "" {
			keys = nil
		}
		if s, ok := keys.(*Scalar); ok && s.Type == String && s.Pattern == "" && s.MinLength == nil && s.MaxLength == nil {
			keys = nil // any string: the default
		}
	}
	if ap, ok := m["additionalProperties"]; ok {
		switch strings.TrimSpace(string(ap)) {
		case "false":
			o.Closed = true
		case "true":
		default:
			o.Additional = p.parse(ap, path+"/additionalProperties")
			if a, isAny := o.Additional.(*Any); isAny && a.Reason == "" && a.Description == "" {
				o.Additional = nil
			}
		}
	}
	if len(o.Props) == 0 && len(req) == 0 && !o.Closed && (o.Additional != nil || keys != nil) {
		values := o.Additional
		if values == nil {
			values = &Any{}
		}
		return &Map{Keys: keys, Values: values, MinProperties: o.MinProperties, MaxProperties: o.MaxProperties}
	}
	if keys != nil {
		p.warn(path, "propertyNames on an object with properties is not checked")
	}
	for _, r := range req {
		if pr := o.Prop(r); pr != nil {
			pr.Required = true
			continue
		}
		// Required but not described: its schema is the additional one.
		var n Node = &Any{}
		if o.Additional != nil {
			n = o.Additional
		}
		o.Props = append(o.Props, Prop{Name: r, Required: true, Node: n})
	}
	return o
}

func escapePointer(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

// orderedObject decodes a JSON object keeping key order.
func orderedObject(raw json.RawMessage) ([]string, rawMap, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, nil, fmt.Errorf("not an object")
	}
	var keys []string
	vals := rawMap{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		k := tok.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, nil, err
		}
		if _, dup := vals[k]; !dup {
			keys = append(keys, k)
		}
		vals[k] = v
	}
	return keys, vals, nil
}

// encodeOrdered writes a JSON object with keys in the given order.
func encodeOrdered(keys []string, vals rawMap) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vals[k])
	}
	b.WriteByte('}')
	return b.Bytes()
}

func readMeta(m rawMap) Meta {
	var meta Meta
	_ = json.Unmarshal(m["title"], &meta.Title)
	_ = json.Unmarshal(m["description"], &meta.Description)
	_ = json.Unmarshal(m["format"], &meta.Format)
	_ = json.Unmarshal(m["deprecated"], &meta.Deprecated)
	if d, ok := m["default"]; ok {
		meta.Default = compact(d)
	}
	if e, ok := m["examples"]; ok {
		var xs []json.RawMessage
		if json.Unmarshal(e, &xs) != nil {
			xs = []json.RawMessage{e}
		}
		for _, x := range xs {
			meta.Examples = append(meta.Examples, compact(x))
		}
	}
	return meta
}

// shapeOnly returns m's validating keywords except drop.
func shapeOnly(m rawMap, drop string) rawMap {
	out := rawMap{}
	for k, v := range m {
		if k != drop && shapeKeys[k] {
			out[k] = v
		}
	}
	return out
}

func compact(raw json.RawMessage) json.RawMessage {
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return raw
	}
	return b.Bytes()
}

func mustJSON(m rawMap) json.RawMessage {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return encodeOrdered(keys, m)
}

func numKey(m rawMap, k string) *float64 {
	var f float64
	if v, ok := m[k]; ok && json.Unmarshal(v, &f) == nil {
		return &f
	}
	return nil
}

func intKey(m rawMap, k string) *int {
	f := numKey(m, k)
	if f == nil || *f < 0 || *f != float64(int(*f)) {
		return nil
	}
	i := int(*f)
	return &i
}

// exclusive reads exclusiveMinimum/Maximum in either form: a number
// (draft-06+), or true beside minimum/maximum (draft-04). It returns the
// exclusive bound and the remaining inclusive one.
func exclusive(m rawMap, k string, inclusive *float64) (*float64, *float64) {
	if f := numKey(m, k); f != nil {
		return f, inclusive
	}
	if b, _ := strconv.ParseBool(string(m[k])); b && inclusive != nil {
		return inclusive, nil
	}
	return nil, inclusive
}
