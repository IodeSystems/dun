package schema

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

const maxMergeDepth = 16

var lowerBounds = map[string]bool{"minimum": true, "exclusiveMinimum": true, "minLength": true, "minItems": true, "minProperties": true}
var upperBounds = map[string]bool{"maximum": true, "exclusiveMaximum": true, "maxLength": true, "maxItems": true, "maxProperties": true}

// Keywords dropped when merging: the root keeps $defs reachable by pointer.
var mergeDrop = map[string]bool{"$schema": true, "$id": true, "id": true, "$defs": true, "definitions": true, "$comment": true}

// merge combines allOf members (local $refs expanded, nested allOf
// flattened) into one schema. why is non-empty when they cannot be merged.
func (p *parser) merge(members []json.RawMessage, depth int) (rawMap, string) {
	var flat []rawMap
	for _, m := range members {
		fs, why := p.flatten(m, depth)
		if why != "" {
			return nil, why
		}
		flat = append(flat, fs...)
	}
	out := rawMap{}
	var propKeys, required []string
	props := rawMap{}
	for _, m := range flat {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := compact(m[k])
			old, had := out[k]
			switch {
			case mergeDrop[k]:
			case k == "properties":
				ks, vs, err := orderedObject(v)
				if err != nil {
					return nil, "properties is not an object"
				}
				for _, pk := range ks {
					pv := compact(vs[pk])
					prev, ok := props[pk]
					switch {
					case !ok:
						propKeys = append(propKeys, pk)
						props[pk] = pv
					case !bytes.Equal(prev, pv):
						props[pk] = encodeOrdered([]string{"allOf"}, rawMap{"allOf": json.RawMessage("[" + string(prev) + "," + string(pv) + "]")})
					}
				}
			case k == "required":
				var rs []string
				if json.Unmarshal(v, &rs) != nil {
					return nil, "required is not an array of strings"
				}
				for _, r := range rs {
					if !contains(required, r) {
						required = append(required, r)
					}
				}
			case !shapeKeys[k]: // annotation: first wins
				if !had {
					out[k] = v
				}
			case !had:
				out[k] = v
			case bytes.Equal(old, v):
			case k == "type":
				t, ok := intersectTypes(old, v)
				if !ok {
					return nil, "members disagree on type (" + string(old) + " vs " + string(v) + ")"
				}
				out[k] = t
			case lowerBounds[k] || upperBounds[k]:
				var a, b float64
				if json.Unmarshal(old, &a) != nil || json.Unmarshal(v, &b) != nil {
					return nil, "members disagree on " + k
				}
				if (lowerBounds[k] && b > a) || (upperBounds[k] && b < a) {
					out[k] = v
				}
			case k == "items" || k == "propertyNames" || (k == "additionalProperties" && isObject(old) && isObject(v)):
				out[k] = encodeOrdered([]string{"allOf"}, rawMap{"allOf": json.RawMessage("[" + string(old) + "," + string(v) + "]")})
			default:
				return nil, "members disagree on " + k
			}
		}
	}
	if len(propKeys) > 0 {
		out["properties"] = encodeOrdered(propKeys, props)
	}
	if len(required) > 0 {
		out["required"], _ = json.Marshal(required)
	}
	return out, ""
}

func (p *parser) flatten(raw json.RawMessage, depth int) ([]rawMap, string) {
	if depth > maxMergeDepth {
		return nil, "recursive allOf"
	}
	switch strings.TrimSpace(string(raw)) {
	case "true":
		return nil, ""
	case "false":
		return nil, "a member is the false schema"
	}
	var m rawMap
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, "a member is not a schema object"
	}
	for _, k := range []string{"anyOf", "oneOf"} {
		if _, ok := m[k]; ok {
			return nil, "a member has " + k
		}
	}
	var out []rawMap
	if r, ok := m["$ref"]; ok {
		var ref string
		if json.Unmarshal(r, &ref) != nil || !strings.HasPrefix(ref, "#") {
			return nil, "a member has a non-local $ref"
		}
		target, ok := lookup(p.root, strings.TrimPrefix(ref, "#"))
		if !ok {
			return nil, "unresolved $ref " + ref
		}
		fs, why := p.flatten(target, depth+1)
		if why != "" {
			return nil, why
		}
		out = append(out, fs...)
		delete(m, "$ref")
	}
	if a, ok := m["allOf"]; ok {
		var ms []json.RawMessage
		if json.Unmarshal(a, &ms) != nil {
			return nil, "allOf is not an array"
		}
		for _, x := range ms {
			fs, why := p.flatten(x, depth+1)
			if why != "" {
				return nil, why
			}
			out = append(out, fs...)
		}
		delete(m, "allOf")
	}
	if len(m) > 0 {
		// The member's own keywords go first so its annotations win.
		out = append([]rawMap{m}, out...)
	}
	return out, ""
}

func intersectTypes(a, b json.RawMessage) (json.RawMessage, bool) {
	ta, _ := typeList(rawMap{"type": a})
	tb, _ := typeList(rawMap{"type": b})
	var out []string
	for _, t := range ta {
		switch {
		case contains(tb, t):
			out = append(out, t)
		case t == "integer" && contains(tb, "number"), t == "number" && contains(tb, "integer"):
			out = append(out, "integer")
		}
	}
	switch len(out) {
	case 0:
		return nil, false
	case 1:
		j, _ := json.Marshal(out[0])
		return j, true
	}
	j, _ := json.Marshal(out)
	return j, true
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func isObject(raw json.RawMessage) bool {
	return bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{"))
}
