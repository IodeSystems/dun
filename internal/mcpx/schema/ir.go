// Package schema turns an MCP tool's JSON Schema into a small IR that the
// mcpx emitters (argv + help, Python, TypeScript) and the runtimes share.
//
// The IR covers the subset of JSON Schema that MCP servers use in practice
// (see Parse). A schema the IR cannot express becomes an Any node whose Reason
// says why, plus a Warning; emitters then take that value as raw JSON.
//
// Validate checks a value against the IR before a call is sent. It is sound
// for rejection, not complete: it rejects only values the schema rejects, and
// it accepts anything it cannot check (Any, a dropped pattern, format). The
// server still validates.
//
// This package has no dun imports (like internal/ctl).
package schema

import "encoding/json"

// Node is one IR node: *Scalar, *Literal, *Array, *Object, *Map, *Union, *Ref
// or *Any.
type Node interface {
	// Info returns the node's annotations.
	Info() *Meta
}

// Meta is the annotation set every node keeps where the schema has it.
type Meta struct {
	Title       string
	Description string
	// Default is the compact JSON of "default"; nil when absent.
	Default json.RawMessage
	// Examples are the compact JSON values of "examples".
	Examples   []json.RawMessage
	Deprecated bool
	// Format is the "format" annotation (uri, date-time, …). Not validated.
	Format string
}

// Info implements Node for every type that embeds Meta.
func (m *Meta) Info() *Meta { return m }

// ScalarType is a JSON Schema primitive type.
type ScalarType string

const (
	String  ScalarType = "string"
	Number  ScalarType = "number"
	Integer ScalarType = "integer"
	Boolean ScalarType = "boolean"
	Null    ScalarType = "null"
)

// Scalar is a primitive value with its checkable constraints.
type Scalar struct {
	Meta
	Type ScalarType
	// Numbers. Exclusive bounds use the draft-06+ numeric form; the
	// draft-04 boolean form is converted.
	Minimum, Maximum                   *float64
	ExclusiveMinimum, ExclusiveMaximum *float64
	MultipleOf                         *float64
	// Strings. Pattern is kept only when it compiles as a Go regexp.
	MinLength, MaxLength *int
	Pattern              string
}

// Literal is a fixed set of allowed values (enum, const). Values may mix
// JSON types; each is compact JSON.
type Literal struct {
	Meta
	Values []json.RawMessage
}

// Array is a homogeneous list.
type Array struct {
	Meta
	Items              Node
	MinItems, MaxItems *int
	UniqueItems        bool
}

// Prop is one named property of an Object, in schema order.
type Prop struct {
	Name     string
	Required bool
	Node     Node
}

// Object is a record with known properties.
type Object struct {
	Meta
	Props []Prop
	// Closed is additionalProperties: false.
	Closed bool
	// Additional is the schema for extra properties when the schema gives
	// one; nil (and not Closed) means any extra property is allowed.
	Additional                   Node
	MinProperties, MaxProperties *int
}

// Prop returns the named property, or nil.
func (o *Object) Prop(name string) *Prop {
	for i := range o.Props {
		if o.Props[i].Name == name {
			return &o.Props[i]
		}
	}
	return nil
}

// Map is an object with no known properties whose values share one schema.
type Map struct {
	Meta
	// Keys is the propertyNames schema; nil means any string key.
	Keys                         Node
	Values                       Node
	MinProperties, MaxProperties *int
}

// Union is anyOf / oneOf, and a type array (["string", "null"]). A value is
// valid when it matches at least one variant (oneOf's "exactly one" is not
// enforced; see the package comment).
type Union struct {
	Meta
	Variants []Node
	// OneOf records that the schema said oneOf.
	OneOf bool
}

// Ref names a type in Schema.Defs. Cycles go through Refs.
type Ref struct {
	Meta
	Name string
}

// Any accepts any value. Reason is empty when the schema itself allows any
// value ({} or true); otherwise it says why the IR fell back.
type Any struct {
	Meta
	Reason string
}

// Fallback reports whether the node is an Any the parser fell back to.
func Fallback(n Node) bool {
	a, ok := n.(*Any)
	return ok && a.Reason != ""
}

// Nullable splits a union of exactly one non-null variant and null.
// It returns that variant and true, or n and false.
func Nullable(n Node) (Node, bool) {
	u, ok := n.(*Union)
	if !ok || len(u.Variants) != 2 {
		return n, false
	}
	for i, v := range u.Variants {
		if s, ok := v.(*Scalar); ok && s.Type == Null {
			return u.Variants[1-i], true
		}
	}
	return n, false
}

// Schema is one parsed JSON Schema: its root and the named types its $refs
// reach. Defs holds only referenced definitions.
type Schema struct {
	Root Node
	Defs map[string]Node
}

// Resolve follows Refs to a non-Ref node. A missing name, or a Ref cycle
// with no node between, gives an *Any.
func (s *Schema) Resolve(n Node) Node {
	for i := 0; i <= len(s.Defs); i++ {
		r, ok := n.(*Ref)
		if !ok {
			return n
		}
		d, ok := s.Defs[r.Name]
		if !ok {
			return &Any{Reason: "unresolved $ref " + r.Name}
		}
		n = d
	}
	return &Any{Reason: "$ref cycle with no type"}
}

// Warning says where (a JSON pointer into the schema) and why the parser
// fell back or dropped a constraint.
type Warning struct {
	Path   string
	Reason string
}

func (w Warning) String() string { return w.Path + ": " + w.Reason }
