package acpgw

// The guard until gwag ships parity (docs/decisions.md "The op input
// guard"): gat v2.12.0's GraphQL bind differs from huma's on inputs, as
// gwag's conformance suite found. On a GraphQL call gat applies no
// default: tag, binds no header param, narrows int8 silently, renders
// uint32 as Int, takes a string into []byte as its bytes (not base64),
// walks a map into a struct past the type's UnmarshalJSON, and leaves an
// embedded struct's fields unset. So no op input has any of these.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/iodesystems/gwag/v2/gw/gat"
)

// gatGap is why t (at field path at) is an input gat v2.12.0 binds wrong;
// "" when it is not.
func gatGap(f reflect.StructField) string {
	switch {
	case f.Anonymous:
		return "an embedded struct (gat leaves its fields unset)"
	case f.Tag.Get("default") != "":
		return "a default: tag (gat does not apply it)"
	case f.Tag.Get("header") != "":
		return "a header param (gat binds none)"
	}
	return ""
}

func typeGap(t reflect.Type) string {
	switch {
	case t.Kind() == reflect.Int8:
		return "int8 (gat narrows it silently)"
	case t.Kind() == reflect.Uint32:
		return "uint32 (gat renders it as Int)"
	case t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8:
		return "[]byte (gat takes a string as its bytes, not base64)"
	case t.Implements(unmarshaler) || reflect.PointerTo(t).Implements(unmarshaler):
		return t.String() + " has its own UnmarshalJSON (gat skips it)"
	}
	return ""
}

var unmarshaler = reflect.TypeFor[json.Unmarshaler]()

// inputGaps walks t's fields, depth first, and names each gap: "<path>:
// <why>".
func inputGaps(t reflect.Type, at string, seen map[reflect.Type]bool) []string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if why := typeGap(t); why != "" {
		return []string{at + ": " + why}
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		return inputGaps(t.Elem(), at+"[]", seen)
	case reflect.Map:
		return append(inputGaps(t.Key(), at+"{key}", seen), inputGaps(t.Elem(), at+"{}", seen)...)
	case reflect.Struct:
	default:
		return nil
	}
	if seen[t] {
		return nil
	}
	seen[t] = true
	var out []string
	for i := range t.NumField() {
		f := t.Field(i)
		p := f.Name
		if at != "" {
			p = at + "." + f.Name
		}
		if why := gatGap(f); why != "" {
			out = append(out, p+": "+why)
			continue
		}
		if !f.IsExported() {
			continue
		}
		out = append(out, inputGaps(f.Type, p, seen)...)
	}
	return out
}

// Every op's input avoids what gat v2.12.0 binds wrong; every op in the
// OpenAPI document has its input recorded (register), so none escapes.
func TestOpInputsAvoidGatGaps(t *testing.T) {
	s, hs := newTestServer(t)
	ids := make([]string, 0, len(s.opInputs))
	for id := range s.opInputs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		for _, g := range inputGaps(s.opInputs[id], "", map[reflect.Type]bool{}) {
			t.Errorf("op %s: input %s. Until gwag ships parity, keep op inputs flat, with no default: tag, header param, int8, uint32, []byte or custom UnmarshalJSON (internal/acpgw/apiguard_test.go; docs/decisions.md \"The op input guard\")", id, g)
		}
	}

	code, _, body := get(t, hs, "/api/schema/openapi", nil)
	if code != http.StatusOK {
		t.Fatalf("/api/schema/openapi: %d %s", code, body)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("%v: %.200s", err, body)
	}
	n := 0
	for _, ops := range doc.Paths {
		for _, o := range ops {
			n++
			if _, ok := s.opInputs[o.OperationID]; !ok {
				t.Errorf("op %s: no input recorded: register it with register (apiops.go)", o.OperationID)
			}
		}
	}
	if n == 0 {
		t.Fatalf("the OpenAPI document lists no op: %.200s", body)
	}
}

// The guard finds each gap it is for.
func TestInputGapsFindEachGap(t *testing.T) {
	type inner struct{ X int }
	var in struct {
		inner
		D   string `default:"x"`
		H   string `header:"X-H"`
		I8  int8
		U32 uint32
		B   []byte
		R   json.RawMessage
		T   time.Time
		N   *struct{ Deep []uint32 }
		OK  int64
	}
	got := strings.Join(inputGaps(reflect.TypeOf(in), "", map[reflect.Type]bool{}), "\n")
	for _, want := range []string{"inner: an embedded", "D: a default:", "H: a header", "I8: int8", "U32: uint32", "B: []byte", "R: []byte", "T: time.Time has its own UnmarshalJSON", "N.Deep[]: uint32"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "OK") {
		t.Errorf("int64 is fine:\n%s", got)
	}
}

// gat v2.12.0 on Longs, pinned on an op of the test's own: a Long input
// sent as a string binds exact past 2^53, sent as a JSON number it does
// not; an answer's int64 past 2^53 loses precision either way (gat
// round-trips an answer through encoding/json into float64). The desk
// sends Longs as strings (gql/client.ts toLong); no dun answer carries an
// int past 2^53 (counts, seqs, tokens).
func TestGatLongParity(t *testing.T) {
	mux := http.NewServeMux()
	conf := huma.DefaultConfig("probe", "1")
	conf.DocsPath, conf.OpenAPIPath, conf.SchemasPath, conf.CreateHooks = "", "", "", nil
	api := humago.New(mux, conf)
	g, err := gat.New()
	if err != nil {
		t.Fatal(err)
	}
	type echo struct {
		S string `json:"s"`
		N int64  `json:"n"`
	}
	gat.Register(api, g, huma.Operation{OperationID: "echo", Method: http.MethodPost, Path: "/echo"},
		func(_ context.Context, in *struct {
			Body struct {
				N int64 `json:"n"`
			}
		}) (*out[echo], error) {
			return &out[echo]{Body: echo{S: strconv.FormatInt(in.Body.N, 10), N: in.Body.N}}, nil
		})
	if err := gat.RegisterHuma(api, g, "/api"); err != nil {
		t.Fatal(err)
	}
	ask := func(n any) echo {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"query": `mutation($n: Long!) { probe { v1 { echo(body: {n: $n}) { s n } } } }`, "variables": map[string]any{"n": n}})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/graphql", strings.NewReader(string(b))))
		var raw struct {
			Data struct {
				Probe struct {
					V1 struct {
						Echo struct {
							S string `json:"s"`
							N string `json:"n"`
						} `json:"echo"`
					} `json:"v1"`
				} `json:"probe"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
			t.Fatalf("%v: %s", err, w.Body)
		}
		e := raw.Data.Probe.V1.Echo
		got, _ := strconv.ParseInt(e.N, 10, 64)
		return echo{S: e.S, N: got}
	}
	const big = "9007199254740993" // 2^53 + 1
	if e := ask(big); e.S != big {
		t.Errorf("a Long string bound %s, want %s exact", e.S, big)
	} else if e.N == 9007199254740993 {
		t.Logf("gat now answers an int64 past 2^53 exact: the note in this test and decisions.md \"The op input guard\" can go")
	}
	if e := ask(json.Number(big)); e.S == big {
		t.Logf("gat now binds a Long sent as a JSON number exact: the note can go")
	}
}
