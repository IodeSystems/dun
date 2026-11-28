package protocol

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// fixture is one testdata/calls case (testdata/calls/README.md).
type fixture struct {
	Name    string            `json:"name"`
	About   string            `json:"about"`
	Socket  string            `json:"socket"`
	Env     map[string]string `json:"env"`
	Request *Request          `json:"request"`
	Reply   *Reply            `json:"reply"`
	Exit    int               `json:"exit"`
	Files   []struct {
		Path string `json:"path"`
		Data string `json:"data"`
	} `json:"files,omitempty"`
}

func loadFixtures(t *testing.T) map[string]fixture {
	t.Helper()
	paths, err := filepath.Glob("../testdata/calls/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	out := map[string]fixture{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var f fixture
		if err := strictDecode(b, &f); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if want := strings.TrimSuffix(filepath.Base(p), ".json"); !strings.HasSuffix(want, "-"+f.Name) {
			t.Errorf("%s: name %q is not the file's", p, f.Name)
		}
		out[filepath.Base(p)] = f
	}
	return out
}

func strictDecode(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

func TestFixtures(t *testing.T) {
	methods := map[string]bool{}
	codes := map[string]bool{}
	exits := map[int]bool{}
	for file, f := range loadFixtures(t) {
		t.Run(file, func(t *testing.T) {
			exits[f.Exit] = true
			if f.Request == nil {
				if f.Reply != nil || f.Exit != ExitNoSocket || f.Socket != "none" {
					t.Fatal("a case with no request is the no-socket case: reply null, exit 4, socket none")
				}
				return
			}
			if !slices.Contains([]string{"session", "dund"}, f.Socket) {
				t.Errorf("socket %q", f.Socket)
			}
			checkFixture(t, f, methods, codes)
		})
	}
	for _, m := range Methods {
		if !methods[m] {
			t.Errorf("no fixture calls %s", m)
		}
	}
	for _, c := range Codes {
		if !codes[c] {
			t.Errorf("no fixture has error code %s", c)
		}
	}
	for _, e := range []int{ExitOK, ExitFailure, ExitUsage, ExitNeedsLogin, ExitNoSocket} {
		if !exits[e] {
			t.Errorf("no fixture exits %d", e)
		}
	}
}

func checkFixture(t *testing.T, f fixture, methods, codes map[string]bool) {
	req, rep := *f.Request, *f.Reply
	validate(t, "request", "envelope", "request", mustJSON(req))
	validate(t, "reply", "envelope", "reply", mustJSON(rep))
	if rep.ID != req.ID {
		t.Errorf("reply id %d, request id %d", rep.ID, req.ID)
	}
	if rep.V != Version {
		t.Errorf("reply v %d", rep.V)
	}
	if f.Socket == "session" && (req.Token != f.Env["DUN_SESSION_TOKEN"] || req.Session != f.Env["DUN_SESSION"]) {
		t.Error("a session request's token and session are DUN_SESSION_TOKEN and DUN_SESSION")
	}
	if f.Socket == "dund" && (req.Token != f.Env["DUN_MCP_TOKEN"] || req.Session != "") {
		t.Error("a dund request's token is DUN_MCP_TOKEN, with no session")
	}
	if got := ExitFor(req.Method, rep); got != f.Exit {
		t.Errorf("exit %d, fixture says %d", got, f.Exit)
	}
	known := slices.Contains(Methods, req.Method)
	if known {
		methods[req.Method] = true
		params := req.Params
		if params == nil {
			params = json.RawMessage(`{}`)
		}
		// bad_request answers params the schema refuses; every other
		// reply is to params it takes.
		bad := rep.Error != nil && rep.Error.Code == CodeBadRequest
		errs := schemaErrors(t, req.Method, "params", params)
		if bad && len(errs) == 0 {
			t.Error("bad_request for params the schema takes")
		}
		if !bad {
			for _, e := range errs {
				t.Errorf("params: %s", e)
			}
			if err := strictDecode(params, paramsType(req.Method)); err != nil {
				t.Errorf("params into Go: %v", err)
			}
		}
	}
	if e := rep.Error; e != nil {
		codes[e.Code] = true
		if !slices.Contains(Codes, e.Code) {
			t.Errorf("code %q", e.Code)
		}
		if e.Data != nil {
			validate(t, "error data", "errors", e.Code, e.Data)
		}
		return
	}
	if !known {
		t.Fatal("a result for an unknown method")
	}
	validate(t, "result", req.Method, "result", rep.Result)
	res := resultType(req.Method)
	if err := strictDecode(rep.Result, res); err != nil {
		t.Fatalf("result into Go: %v", err)
	}
	// What Go decodes, it writes back as it came (unknown block fields too).
	back, _ := json.Marshal(res)
	a, _ := CanonicalJSON(rep.Result)
	b, _ := CanonicalJSON(back)
	if !bytes.Equal(a, b) {
		t.Errorf("result round trip\n  in %s\n out %s", a, b)
	}
	switch r := res.(type) {
	case *ToolsResult:
		checkHashes(t, *r)
	case *CallResult:
		checkFiles(t, f, *r)
	}
}

func checkHashes(t *testing.T, r ToolsResult) {
	var ins []HashInput
	for i, tool := range r.Tools {
		h, err := ToolHash(tool.Input())
		if err != nil {
			t.Fatal(err)
		}
		if h != tool.Hash {
			t.Errorf("%s: hash %s, computed %s", tool.Name, tool.Hash, h)
		}
		if i > 0 && r.Tools[i-1].Name >= tool.Name {
			t.Errorf("tools not in name order at %s", tool.Name)
		}
		ins = append(ins, tool.Input())
	}
	h, err := ToolsHash(ins)
	if err != nil {
		t.Fatal(err)
	}
	if h != r.ToolsHash {
		t.Errorf("tools_hash %s, computed %s", r.ToolsHash, h)
	}
}

func checkFiles(t *testing.T, f fixture, r CallResult) {
	var params CallParams
	_ = json.Unmarshal(f.Request.Params, &params)
	if params.OutDir == "" && len(r.Files) > 0 {
		t.Error("files with no out_dir")
	}
	paths := map[string]bool{}
	for _, b := range r.Content {
		if b.Path != "" {
			paths[b.Path] = true
		}
		if b.Resource != nil && b.Resource.Path != "" {
			paths[b.Resource.Path] = true
			if b.Resource.Blob != "" {
				t.Error("a spilled resource keeps its blob")
			}
		}
		if b.Path != "" && (b.Data != "" || b.Text != "") {
			t.Error("a spilled block keeps its data or text")
		}
	}
	if len(paths) != len(r.Files) || len(f.Files) != len(r.Files) {
		t.Errorf("%d spilled blocks, %d files, %d fixture files", len(paths), len(r.Files), len(f.Files))
	}
	for i, file := range r.Files {
		if !paths[file.Path] {
			t.Errorf("file %s is no block's path", file.Path)
		}
		if !strings.HasPrefix(file.Path, params.OutDir+"/") {
			t.Errorf("file %s not in out_dir %s", file.Path, params.OutDir)
		}
		if i < len(f.Files) {
			data, err := base64.StdEncoding.DecodeString(f.Files[i].Data)
			if err != nil || f.Files[i].Path != file.Path || int64(len(data)) != file.Bytes {
				t.Errorf("file %s: fixture %s, %d bytes (%v), result says %d", file.Path, f.Files[i].Path, len(data), err, file.Bytes)
			}
		}
	}
}

func paramsType(method string) any {
	switch method {
	case MethodServers:
		return &ServersParams{}
	case MethodTools:
		return &ToolsParams{}
	case MethodBindings:
		return &BindingsParams{}
	}
	return &CallParams{}
}

func resultType(method string) any {
	switch method {
	case MethodServers:
		return &ServersResult{}
	case MethodTools:
		return &ToolsResult{}
	case MethodBindings:
		return &BindingsResult{}
	}
	return &CallResult{}
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func TestExitForCode(t *testing.T) {
	want := map[string]int{
		CodeBadRequest: 2, CodeNotAllowed: 1, CodeUnknownServer: 2, CodeUnknownTool: 2,
		CodeToolOff: 1, CodeInvalidArgs: 2, CodeStale: 2, CodeNeedsLogin: 3, CodeUnavailable: 1,
		CodeUpstream: 1, CodeTimeout: 1, CodeTooLarge: 1, CodeInternal: 1, "a_new_code": 1,
	}
	for code, e := range want {
		if got := ExitForCode(code); got != e {
			t.Errorf("%s: exit %d, want %d", code, got, e)
		}
	}
	if got := ExitFor(MethodCall, Reply{Result: json.RawMessage(`not json`)}); got != ExitFailure {
		t.Errorf("an unreadable call result: exit %d", got)
	}
}

func TestSchemaFiles(t *testing.T) {
	for _, name := range append([]string{"envelope", "errors"}, Methods...) {
		b, err := SchemaFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := SchemaDef("mcp.call", "nope"); err == nil {
		t.Error("no error for a missing def")
	}
}

// validate checks v against $defs/def of schema/<file>.json, with the
// keywords the mcpx schemas use: $ref (local), type, const, enum,
// required, properties, additionalProperties false, items, pattern,
// minimum, oneOf.
func validate(t *testing.T, what, file, def string, v json.RawMessage) {
	t.Helper()
	for _, e := range schemaErrors(t, file, def, v) {
		t.Errorf("%s (%s#%s): %s", what, file, def, e)
	}
}

func schemaErrors(t *testing.T, file, def string, v json.RawMessage) []string {
	t.Helper()
	s, err := SchemaDef(file, def)
	if err != nil {
		t.Fatalf("%s#%s: %v", file, def, err)
	}
	var val any
	if err := json.Unmarshal(v, &val); err != nil {
		t.Fatalf("%s#%s: %v", file, def, err)
	}
	return check(s["$defs"].(map[string]any), s, val, "")
}

func check(defs, s map[string]any, v any, at string) []string {
	if ref, ok := s["$ref"].(string); ok {
		return check(defs, defs[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any), v, at)
	}
	var errs []string
	fail := func(f string, a ...any) { errs = append(errs, at+": "+fmt.Sprintf(f, a...)) }
	if ty, ok := s["type"].(string); ok && !isType(ty, v) {
		fail("not %s: %v", ty, v)
		return errs
	}
	if c, ok := s["const"]; ok && fmt.Sprint(c) != fmt.Sprint(v) {
		fail("not %v", c)
	}
	if en, ok := s["enum"].([]any); ok && !slices.ContainsFunc(en, func(e any) bool { return e == v }) {
		fail("%v not in %v", v, en)
	}
	if p, ok := s["pattern"].(string); ok {
		if str, _ := v.(string); !regexp.MustCompile(p).MatchString(str) {
			fail("%q does not match %s", str, p)
		}
	}
	if m, ok := s["minimum"].(float64); ok {
		if n, _ := v.(float64); n < m {
			fail("%v under %v", n, m)
		}
	}
	if one, ok := s["oneOf"].([]any); ok {
		n := 0
		for _, sub := range one {
			if len(check(defs, sub.(map[string]any), v, at)) == 0 {
				n++
			}
		}
		if n != 1 {
			fail("matches %d of oneOf, want 1", n)
		}
	}
	if obj, ok := v.(map[string]any); ok {
		for _, r := range asList(s["required"]) {
			if _, ok := obj[r.(string)]; !ok {
				fail("no %s", r)
			}
		}
		props, _ := s["properties"].(map[string]any)
		for k, x := range obj {
			ps, ok := props[k].(map[string]any)
			if !ok {
				if s["additionalProperties"] == false {
					fail("unknown key %s", k)
				}
				continue
			}
			errs = append(errs, check(defs, ps, x, at+"/"+k)...)
		}
	}
	if arr, ok := v.([]any); ok {
		if items, ok := s["items"].(map[string]any); ok {
			for i, x := range arr {
				errs = append(errs, check(defs, items, x, fmt.Sprintf("%s/%d", at, i))...)
			}
		}
	}
	return errs
}

func asList(v any) []any { l, _ := v.([]any); return l }

func isType(ty string, v any) bool {
	switch ty {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == float64(int64(f))
	case "null":
		return v == nil
	}
	return false
}
