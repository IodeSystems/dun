package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Error is one validation failure. Path is a JSON path ($, $.a[0], $["x-y"]).
type Error struct {
	Path string
	Msg  string
}

func (e Error) Error() string { return e.Path + ": " + e.Msg }

// ValidateJSON decodes raw and validates it.
func (s *Schema) ValidateJSON(raw []byte) []Error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return []Error{{Path: "$", Msg: "not JSON: " + err.Error()}}
	}
	return s.Validate(v)
}

// Validate checks a decoded JSON value (nil, bool, string, float64, int,
// int64, json.Number, []any, map[string]any) against the IR. See the
// package comment: it rejects only what the schema rejects.
func (s *Schema) Validate(v any) []Error {
	var errs []Error
	s.validate(s.Root, v, "$", &errs)
	return errs
}

func (s *Schema) validate(n Node, v any, path string, errs *[]Error) {
	add := func(format string, a ...any) {
		*errs = append(*errs, Error{Path: path, Msg: fmt.Sprintf(format, a...)})
	}
	switch n := s.Resolve(n).(type) {
	case *Any:
	case *Scalar:
		s.scalar(n, v, add)
	case *Literal:
		for _, want := range n.Values {
			if equalJSON(want, v) {
				return
			}
		}
		vals := make([]string, len(n.Values))
		for i, x := range n.Values {
			vals[i] = string(x)
		}
		add("must be one of %s", strings.Join(vals, ", "))
	case *Array:
		a, ok := v.([]any)
		if !ok {
			add("must be an array, got %s", kindOf(v))
			return
		}
		if n.MinItems != nil && len(a) < *n.MinItems {
			add("must have at least %d items", *n.MinItems)
		}
		if n.MaxItems != nil && len(a) > *n.MaxItems {
			add("must have at most %d items", *n.MaxItems)
		}
		if n.UniqueItems {
			seen := map[string]int{}
			for i, x := range a {
				k := canonical(x)
				if j, dup := seen[k]; dup {
					add("items %d and %d are equal; items must be unique", j, i)
					break
				}
				seen[k] = i
			}
		}
		for i, x := range a {
			s.validate(n.Items, x, path+"["+strconv.Itoa(i)+"]", errs)
		}
	case *Object:
		m, ok := v.(map[string]any)
		if !ok {
			add("must be an object, got %s", kindOf(v))
			return
		}
		countProps(m, n.MinProperties, n.MaxProperties, add)
		for _, p := range n.Props {
			x, ok := m[p.Name]
			if !ok {
				if p.Required {
					add("missing required property %s", strconv.Quote(p.Name))
				}
				continue
			}
			s.validate(p.Node, x, childPath(path, p.Name), errs)
		}
		for _, k := range sortedKeys(m) {
			if n.Prop(k) != nil {
				continue
			}
			switch {
			case n.Closed:
				*errs = append(*errs, Error{Path: childPath(path, k), Msg: "unknown property" + known(n)})
			case n.Additional != nil:
				s.validate(n.Additional, m[k], childPath(path, k), errs)
			}
		}
	case *Map:
		m, ok := v.(map[string]any)
		if !ok {
			add("must be an object, got %s", kindOf(v))
			return
		}
		countProps(m, n.MinProperties, n.MaxProperties, add)
		for _, k := range sortedKeys(m) {
			if n.Keys != nil {
				var kerrs []Error
				s.validate(n.Keys, k, childPath(path, k), &kerrs)
				for _, e := range kerrs {
					*errs = append(*errs, Error{Path: e.Path, Msg: "key " + e.Msg})
				}
			}
			s.validate(n.Values, m[k], childPath(path, k), errs)
		}
	case *Union:
		var best []Error
		matchedKind := 0
		for _, variant := range n.Variants {
			var verrs []Error
			s.validate(variant, v, path, &verrs)
			if len(verrs) == 0 {
				return
			}
			if s.kindMatches(variant, v) {
				matchedKind++
				best = verrs
			}
		}
		if matchedKind == 1 {
			// One variant has the value's JSON kind: its errors say the most.
			*errs = append(*errs, best...)
			return
		}
		names := make([]string, len(n.Variants))
		for i, variant := range n.Variants {
			names[i] = s.describe(variant)
		}
		add("matches none of: %s", strings.Join(names, " | "))
	default:
		add("unknown IR node %T", n)
	}
}

func (s *Schema) scalar(n *Scalar, v any, add func(string, ...any)) {
	switch n.Type {
	case Null:
		if v != nil {
			add("must be null, got %s", kindOf(v))
		}
	case Boolean:
		if _, ok := v.(bool); !ok {
			add("must be a boolean, got %s", kindOf(v))
		}
	case String:
		str, ok := v.(string)
		if !ok {
			add("must be a string, got %s", kindOf(v))
			return
		}
		l := utf8.RuneCountInString(str)
		if n.MinLength != nil && l < *n.MinLength {
			add("must be at least %d characters", *n.MinLength)
		}
		if n.MaxLength != nil && l > *n.MaxLength {
			add("must be at most %d characters", *n.MaxLength)
		}
		if n.Pattern != "" {
			if re, err := regexp.Compile(n.Pattern); err == nil && !re.MatchString(str) {
				add("must match pattern %s", strconv.Quote(n.Pattern))
			}
		}
	case Number, Integer:
		f, ok := toFloat(v)
		if !ok {
			add("must be a%s, got %s", map[ScalarType]string{Number: " number", Integer: "n integer"}[n.Type], kindOf(v))
			return
		}
		if n.Type == Integer && f != math.Trunc(f) {
			add("must be an integer, got %s", fmtNum(f))
		}
		if n.Minimum != nil && f < *n.Minimum {
			add("must be >= %s", fmtNum(*n.Minimum))
		}
		if n.Maximum != nil && f > *n.Maximum {
			add("must be <= %s", fmtNum(*n.Maximum))
		}
		if n.ExclusiveMinimum != nil && f <= *n.ExclusiveMinimum {
			add("must be > %s", fmtNum(*n.ExclusiveMinimum))
		}
		if n.ExclusiveMaximum != nil && f >= *n.ExclusiveMaximum {
			add("must be < %s", fmtNum(*n.ExclusiveMaximum))
		}
		if n.MultipleOf != nil && *n.MultipleOf > 0 {
			q := f / *n.MultipleOf
			if math.Abs(q-math.Round(q)) > 1e-9 {
				add("must be a multiple of %s", fmtNum(*n.MultipleOf))
			}
		}
	}
}

// kindMatches reports whether v has the JSON kind variant expects.
func (s *Schema) kindMatches(n Node, v any) bool {
	switch n := s.Resolve(n).(type) {
	case *Scalar:
		switch n.Type {
		case Null:
			return v == nil
		case Boolean:
			_, ok := v.(bool)
			return ok
		case String:
			_, ok := v.(string)
			return ok
		default:
			_, ok := toFloat(v)
			return ok
		}
	case *Literal:
		for _, x := range n.Values {
			var lv any
			if json.Unmarshal(x, &lv) == nil && kindOf(lv) == kindOf(v) {
				return true
			}
		}
		return false
	case *Array:
		_, ok := v.([]any)
		return ok
	case *Object, *Map:
		_, ok := v.(map[string]any)
		return ok
	}
	return false
}

// describe is a short name for a node in union errors.
func (s *Schema) describe(n Node) string {
	switch n := n.(type) {
	case *Scalar:
		return string(n.Type)
	case *Literal:
		vals := make([]string, len(n.Values))
		for i, x := range n.Values {
			vals[i] = string(x)
		}
		return strings.Join(vals, " | ")
	case *Array:
		return "array"
	case *Object:
		if len(n.Props) > 0 {
			names := make([]string, 0, len(n.Props))
			for _, p := range n.Props {
				if p.Required {
					names = append(names, p.Name)
				}
			}
			if len(names) > 0 {
				return "object{" + strings.Join(names, ",") + "}"
			}
		}
		return "object"
	case *Map:
		return "map"
	case *Union:
		return "union"
	case *Ref:
		return n.Name
	}
	return "any"
}

func known(o *Object) string {
	if len(o.Props) == 0 {
		return ""
	}
	names := make([]string, len(o.Props))
	for i, p := range o.Props {
		names[i] = p.Name
	}
	return " (known: " + strings.Join(names, ", ") + ")"
}

func countProps(m map[string]any, min, max *int, add func(string, ...any)) {
	if min != nil && len(m) < *min {
		add("must have at least %d properties", *min)
	}
	if max != nil && len(m) > *max {
		add("must have at most %d properties", *max)
	}
}

var identRe = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

func childPath(path, name string) string {
	if identRe.MatchString(name) {
		return path + "." + name
	}
	return path + "[" + strconv.Quote(name) + "]"
}

func sortedKeys(m map[string]any) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

func fmtNum(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }

func kindOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	if _, ok := toFloat(v); ok {
		return "number"
	}
	return fmt.Sprintf("%T", v)
}

// equalJSON compares a literal (compact JSON) with a decoded value;
// numbers compare by value (1 == 1.0).
func equalJSON(lit json.RawMessage, v any) bool {
	dec := json.NewDecoder(bytes.NewReader(lit))
	dec.UseNumber()
	var want any
	if dec.Decode(&want) != nil {
		return false
	}
	return canonical(want) == canonical(v)
}

// canonical is a key that is equal for equal JSON values.
func canonical(v any) string {
	switch x := v.(type) {
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = canonical(e)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case map[string]any:
		ks := sortedKeys(x)
		parts := make([]string, len(ks))
		for i, k := range ks {
			parts[i] = strconv.Quote(k) + ":" + canonical(x[k])
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	if f, ok := toFloat(v); ok {
		return "n" + fmtNum(f)
	}
	b, _ := json.Marshal(v)
	return string(b)
}
