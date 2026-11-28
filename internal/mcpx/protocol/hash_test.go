package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

// The vectors were computed outside Go (Python: json.dumps(sort_keys=True,
// separators=(",", ":"), ensure_ascii=False), which is RFC 8785 for integer
// numbers and keys in the Basic Multilingual Plane), so a change in this
// package's canonical form fails here.
var (
	searchRepos = HashInput{
		Name:        "search_repos",
		Description: "Search repositories — «quoted» é中😀\n\ttab",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","description":"q\"x\\y"},"limit":{"type":"integer","minimum":1,"maximum":100}},"required":["query"]}`),
	}
	getFile = HashInput{
		Name:         "get_file",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`),
		OutputSchema: json.RawMessage(`{"type":"object","properties":{"content":{"type":"string"}}}`),
	}
)

const (
	searchReposHash = "1d2c91f6f7bca6a2530b58425c34f081f3a7f9f3cd0ec4edcce10c59508f1e11"
	getFileHash     = "f8fab5206de3102c2ca4bff68923c1bea0d92a7d531cc626763ac8ff58620d6c"
	listHash        = "614d85a6758cd4b0cf650cfb12474c24cb27d8c3a066b8d4153b786d457798eb"
)

func TestToolHash_Vectors(t *testing.T) {
	for _, c := range []struct {
		in   HashInput
		want string
	}{{searchRepos, searchReposHash}, {getFile, getFileHash}} {
		got, err := ToolHash(c.in)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: hash %s, want %s", c.in.Name, got, c.want)
		}
	}
}

func TestToolsHash_OrderFree(t *testing.T) {
	for _, list := range [][]HashInput{{searchRepos, getFile}, {getFile, searchRepos}} {
		got, err := ToolsHash(list)
		if err != nil {
			t.Fatal(err)
		}
		if got != listHash {
			t.Errorf("tools hash %s, want %s", got, listHash)
		}
	}
}

// Key order, whitespace and escapes the sender chose do not change a hash.
func TestToolHash_SameSchemaOtherBytes(t *testing.T) {
	other := searchRepos
	other.InputSchema = json.RawMessage(`{
	  "required": ["query"],
	  "properties": {
	    "limit": {"maximum": 100.0, "minimum": 1e0, "type": "integer"},
	    "query": {"description": "q\u0022x\\y", "type": "string"}
	  },
	  "type": "object"
	}`)
	got, err := ToolHash(other)
	if err != nil {
		t.Fatal(err)
	}
	if got != searchReposHash {
		t.Errorf("hash %s, want %s", got, searchReposHash)
	}
}

func TestToolHash_EachFieldCounts(t *testing.T) {
	base, _ := ToolHash(getFile)
	for name, edit := range map[string]func(*HashInput){
		"name":         func(h *HashInput) { h.Name = "get_files" },
		"description":  func(h *HashInput) { h.Description = "x" },
		"inputSchema":  func(h *HashInput) { h.InputSchema = json.RawMessage(`{"type":"object"}`) },
		"outputSchema": func(h *HashInput) { h.OutputSchema = nil },
	} {
		h := getFile
		edit(&h)
		got, err := ToolHash(h)
		if err != nil {
			t.Fatal(err)
		}
		if got == base {
			t.Errorf("%s changed, hash did not", name)
		}
	}
}

// An absent schema and a JSON null are the same; an empty object is not.
func TestToolHash_AbsentIsNull(t *testing.T) {
	a := HashInput{Name: "x"}
	b := HashInput{Name: "x", InputSchema: json.RawMessage(`null`), OutputSchema: json.RawMessage(" ")}
	c := HashInput{Name: "x", InputSchema: json.RawMessage(`{}`)}
	ha, _ := ToolHash(a)
	hb, _ := ToolHash(b)
	hc, _ := ToolHash(c)
	if ha != hb {
		t.Errorf("absent %s, null %s", ha, hb)
	}
	if ha == hc {
		t.Error("absent and {} hash the same")
	}
}

func TestToolHash_BadSchema(t *testing.T) {
	if _, err := ToolHash(HashInput{Name: "x", InputSchema: json.RawMessage(`{`)}); err == nil {
		t.Error("no error for a broken schema")
	}
}

func TestCanonicalJSON(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"b":1,"a":[true,false,null]}`, `{"a":[true,false,null],"b":1}`},
		// numbers: ECMAScript's form
		{`[1.0, -0, 0.5, 1e21, 1e20, 1.5e-7, 0.000001, 123456789012345678901234]`,
			`[1,0,0.5,1e+21,100000000000000000000,1.5e-7,0.000001,1.2345678901234569e+23]`},
		// strings: only " \ and control characters escaped; the rest raw
		{`"\u0041\u00e9\u4e2d\ud83d\ude00<>&\u2028\u007f"`, "\"A\u00e9\u4e2d\U0001f600<>&\u2028\u007f\""},
		{`"\u0000\u0001\b\f\n\r\t\u001f\"\\/"`, `"\u0000\u0001\b\f\n\r\t\u001f\"\\/"`},
		// keys: UTF-16 order, so U+1F600 (surrogate D83D) sorts before U+FF61
		{`{"\uff61":1,"\ud83d\ude00":2,"a":3,"\u00e9":4}`, "{\"a\":3,\"\u00e9\":4,\"\U0001f600\":2,\"\uff61\":1}"},
		{`{"aa":1,"a":2,"":3}`, `{"":3,"a":2,"aa":1}`},
	} {
		got, err := CanonicalJSON([]byte(c.in))
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if string(got) != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

func TestCanonicalJSON_Refuses(t *testing.T) {
	for _, in := range []string{`{`, `1 2`, ``} {
		if _, err := CanonicalJSON([]byte(in)); err == nil {
			t.Errorf("%q: no error", in)
		}
	}
	if _, err := Canonical(struct{}{}); err == nil || !strings.Contains(err.Error(), "not a JSON value") {
		t.Errorf("a struct: %v", err)
	}
}

func TestCanonical_JSONNumber(t *testing.T) {
	got, err := Canonical(map[string]any{"n": json.Number("2.50")})
	if err != nil || string(got) != `{"n":2.5}` {
		t.Errorf("%s %v", got, err)
	}
}
