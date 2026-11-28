package schema

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name, schema, value string
		want                []string // "path: msg substring"; empty = valid
	}{
		{"string ok", `{"type":"string"}`, `"x"`, nil},
		{"string wrong", `{"type":"string"}`, `1`, []string{"$: must be a string, got number"}},
		{"integer accepts 1.0", `{"type":"integer"}`, `1.0`, nil},
		{"integer rejects 1.5", `{"type":"integer"}`, `1.5`, []string{"$: must be an integer"}},
		{"number bounds", `{"type":"number","minimum":1,"exclusiveMaximum":5}`, `5`, []string{"$: must be < 5"}},
		{"draft4 exclusive", `{"type":"number","minimum":0,"exclusiveMinimum":true}`, `0`, []string{"$: must be > 0"}},
		{"multipleOf", `{"type":"number","multipleOf":0.5}`, `1.25`, []string{"$: must be a multiple of 0.5"}},
		{"multipleOf ok", `{"type":"number","multipleOf":0.1}`, `0.3`, nil},
		{"length runes", `{"type":"string","maxLength":2}`, `"éé"`, nil},
		{"minLength", `{"type":"string","minLength":2}`, `"é"`, []string{"$: must be at least 2 characters"}},
		{"pattern", `{"type":"string","pattern":"^[a-z]+$"}`, `"A"`, []string{"$: must match pattern"}},
		{"non-RE2 pattern not checked", `{"type":"string","pattern":"^(?!x)"}`, `"x"`, nil},
		{"format not checked", `{"type":"string","format":"email"}`, `"nope"`, nil},
		{"boolean", `{"type":"boolean"}`, `"true"`, []string{"$: must be a boolean, got string"}},
		{"null", `{"type":"null"}`, `0`, []string{"$: must be null"}},

		{"enum mixed ok", `{"enum":["a",1,null,{"k":[1]}]}`, `{"k":[1.0]}`, nil},
		{"enum number by value", `{"enum":[1]}`, `1.0`, nil},
		{"enum miss", `{"enum":["a",1,null]}`, `"b"`, []string{`$: must be one of "a", 1, null`}},
		{"const", `{"const":"x"}`, `"y"`, []string{`$: must be one of "x"`}},

		{"required missing", `{"type":"object","properties":{"a":{"type":"string"}},"required":["a"]}`, `{}`, []string{`$: missing required property "a"`}},
		{"required not in properties", `{"type":"object","required":["a"]}`, `{}`, []string{`$: missing required property "a"`}},
		{"closed object", `{"type":"object","properties":{"a":{}},"additionalProperties":false}`, `{"a":1,"b-c":2}`, []string{`$["b-c"]: unknown property (known: a)`}},
		{"open object allows extra", `{"type":"object","properties":{"a":{}}}`, `{"b":1}`, nil},
		{"additional schema", `{"type":"object","properties":{"a":{}},"additionalProperties":{"type":"string"}}`, `{"a":1,"b":2}`, []string{"$.b: must be a string"}},
		{"map values", `{"type":"object","additionalProperties":{"type":"integer"}}`, `{"x":1,"y":"2"}`, []string{"$.y: must be an integer"}},
		{"map keys", `{"type":"object","propertyNames":{"pattern":"^[a-z]+$"}}`, `{"ok":1,"Bad":2}`, []string{"$.Bad: key must match pattern"}},
		{"property counts", `{"type":"object","minProperties":1}`, `{}`, []string{"$: must have at least 1 properties"}},
		{"object wrong kind", `{"type":"object"}`, `[]`, []string{"$: must be an object, got array"}},

		{"array items path", `{"type":"array","items":{"type":"object","properties":{"x":{"type":"integer"}},"required":["x"]}}`, `[{"x":1},{"y":2}]`, []string{`$[1]: missing required property "x"`}},
		{"nested arrays", `{"type":"array","items":{"type":"array","items":{"type":"string"}}}`, `[["a"],["b",3]]`, []string{"$[1][1]: must be a string"}},
		{"array counts", `{"type":"array","minItems":2,"maxItems":3}`, `[1]`, []string{"$: must have at least 2 items"}},
		{"unique", `{"type":"array","uniqueItems":true}`, `[1,2,1.0]`, []string{"$: items 0 and 2 are equal"}},

		{"nullable ok", `{"type":["string","null"]}`, `null`, nil},
		{"nullable wrong", `{"type":["string","null"]}`, `1`, []string{"$: matches none of: string | null"}},
		{"openapi nullable", `{"type":"integer","nullable":true}`, `null`, nil},
		{"anyOf enum null: kind match gives the variant's error", `{"anyOf":[{"enum":["light","dark"]},{"type":"null"}]}`, `"blue"`, []string{`$: must be one of "light", "dark"`}},
		{"oneOf objects: discriminated", `{"oneOf":[{"type":"object","properties":{"kind":{"const":"c"},"r":{"type":"number"}},"required":["kind","r"]},{"type":"object","properties":{"kind":{"const":"s"}},"required":["kind"]}]}`, `{"kind":"c","r":1}`, nil},
		{"oneOf overlap not enforced", `{"oneOf":[{"type":"string"},{"type":"string","format":"uri"}]}`, `"x"`, nil},
		{"oneOf objects: none", `{"oneOf":[{"type":"object","required":["a"]},{"type":"object","required":["b"]}]}`, `{}`, []string{"$: matches none of: object{a} | object{b}"}},
		{"sibling distribution", `{"type":"object","properties":{"id":{"type":"string"},"path":{"type":"string"}},"anyOf":[{"required":["id"]},{"required":["path"]}]}`, `{"path":"p"}`, nil},

		{"ref cycle", `{"$ref":"#/$defs/N","$defs":{"N":{"type":"object","properties":{"c":{"type":"array","items":{"$ref":"#/$defs/N"}},"v":{"type":"integer"}}}}}`, `{"c":[{"c":[{"v":"x"}]}]}`, []string{"$.c[0].c[0].v: must be an integer"}},
		{"root recursion", `{"type":"object","properties":{"next":{"$ref":"#"},"v":{"type":"string"}}}`, `{"next":{"next":{"v":1}}}`, []string{"$.next.next.v: must be a string"}},
		{"ref to ref cycle accepts", `{"$ref":"#/$defs/A","$defs":{"A":{"$ref":"#/$defs/B"},"B":{"$ref":"#/$defs/A"}}}`, `1`, nil},
		{"allOf merged", `{"allOf":[{"type":"object","properties":{"a":{"type":"string"}},"required":["a"]},{"properties":{"b":{"type":"integer"}},"required":["b"]}]}`, `{"a":"x"}`, []string{`$: missing required property "b"`}},
		{"allOf bounds tighten", `{"allOf":[{"type":"integer","minimum":0},{"minimum":10}]}`, `5`, []string{"$: must be >= 10"}},
		{"fallback accepts anything", `{"type":"object","properties":{"t":{"prefixItems":[{"type":"string"}],"type":"array"}}}`, `{"t":"not even an array"}`, nil},
		{"empty schema", `{}`, `[1,{"x":null}]`, nil},
		{"keyword-ish names", `{"type":"object","properties":{"class":{"type":"string"},"from":{"type":"integer"}}}`, `{"class":1,"from":"x"}`, []string{"$.class: must be a string", "$.from: must be an integer"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := Parse(json.RawMessage(tt.schema))
			errs := s.ValidateJSON([]byte(tt.value))
			if len(errs) != len(tt.want) {
				t.Fatalf("got %d errors %v, want %v\n%s", len(errs), errs, tt.want, Dump(s))
			}
			for i, w := range tt.want {
				if !strings.Contains(errs[i].Error(), w) {
					t.Errorf("error %d = %q, want it to contain %q", i, errs[i].Error(), w)
				}
			}
		})
	}
}

func TestValidateGoValues(t *testing.T) {
	s, _ := Parse(json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer","maximum":3},"f":{"type":"number"}},"required":["n"]}`))
	if errs := s.Validate(map[string]any{"n": 3, "f": float32(1.5)}); len(errs) != 0 {
		t.Fatalf("Go ints and float32 should validate: %v", errs)
	}
	if errs := s.Validate(map[string]any{"n": int64(4)}); len(errs) != 1 {
		t.Fatalf("int64 over maximum: %v", errs)
	}
}

func TestValidateBadJSON(t *testing.T) {
	s, _ := Parse(json.RawMessage(`{}`))
	if errs := s.ValidateJSON([]byte(`{`)); len(errs) != 1 || errs[0].Path != "$" {
		t.Fatalf("got %v", errs)
	}
}

// Every real snapshot tool accepts its schema's own defaults and examples
// at the property where they are declared.
func TestDefaultsValidate(t *testing.T) {
	for _, f := range snapshots(t) {
		raw, _ := os.ReadFile(f)
		docs, err := ParseToolsList(raw)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range docs {
			o, ok := d.Input.Root.(*Object)
			if !ok {
				continue
			}
			for _, p := range o.Props {
				m := p.Node.Info()
				vals := append([]json.RawMessage{}, m.Examples...)
				if m.Default != nil {
					vals = append(vals, m.Default)
				}
				for _, v := range vals {
					sub := &Schema{Root: p.Node, Defs: d.Input.Defs}
					if errs := sub.ValidateJSON(v); len(errs) > 0 {
						t.Errorf("%s %s.%s: own default/example %s fails: %v", f, d.Name, p.Name, v, errs)
					}
				}
			}
		}
	}
}

func TestParseTool(t *testing.T) {
	if _, err := ParseTool(json.RawMessage(`{"inputSchema":{}}`)); err == nil {
		t.Fatal("a tool with no name should fail")
	}
	if _, err := ParseToolsList(json.RawMessage(`[]`)); err == nil {
		t.Fatal("a non-object tools/list should fail")
	}
	d, err := ParseTool(json.RawMessage(`{"name":"x","inputSchema":{"type":"object","properties":{"a":{"not":{}}}},"outputSchema":{"$ref":"https://x"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Warnings) != 2 || !strings.HasPrefix(d.Warnings[0].Path, "inputSchema#/properties/a") || !strings.HasPrefix(d.Warnings[1].Path, "outputSchema#") {
		t.Fatalf("warnings: %v", d.Warnings)
	}
}

func TestNullable(t *testing.T) {
	s, _ := Parse(json.RawMessage(`{"type":["integer","null"]}`))
	inner, ok := Nullable(s.Root)
	if !ok || inner.(*Scalar).Type != Integer {
		t.Fatalf("Nullable: %v %v", inner, ok)
	}
	s, _ = Parse(json.RawMessage(`{"type":["integer","string"]}`))
	if _, ok := Nullable(s.Root); ok {
		t.Fatal("integer|string is not nullable")
	}
}

func TestPropertyOrderKept(t *testing.T) {
	s, _ := Parse(json.RawMessage(`{"type":"object","properties":{"z":{},"a":{},"m":{}}}`))
	o := s.Root.(*Object)
	var got []string
	for _, p := range o.Props {
		got = append(got, p.Name)
	}
	if strings.Join(got, ",") != "z,a,m" {
		t.Fatalf("order %v", got)
	}
}
