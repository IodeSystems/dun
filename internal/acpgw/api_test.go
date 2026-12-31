package acpgw

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/iodesystems/std/testwait"
)

// apiSchemaFile is the committed SDL of the gateway's gat API. The desk
// generates its typed documents from it (desk/src/gql/gen.test.ts).
const apiSchemaFile = "api.graphql"

func apiCall(t *testing.T, s *Server, method, path, body string) (int, []byte) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+s.Token)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	b, _ := io.ReadAll(w.Result().Body)
	return w.Code, b
}

// The build's SDL is the committed one: a change to an op's types is a
// reviewed diff of api.graphql, and the desk's documents are generated
// from it.
func TestAPISchemaCommitted(t *testing.T) {
	t.Parallel()
	s := NewServer(Config{}, "tok", t.Logf)
	code, sdl := apiCall(t, s, http.MethodGet, "/api/schema/graphql", "")
	if code != http.StatusOK || len(sdl) == 0 {
		t.Fatalf("GET /api/schema/graphql: %d %s", code, sdl)
	}
	if os.Getenv("DUN_UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(apiSchemaFile, sdl, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(apiSchemaFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, sdl) {
		t.Fatalf("internal/acpgw/%s is not the build's SDL. Regenerate it, then the desk's documents:\n"+
			"  DUN_UPDATE_GOLDEN=1 go test ./internal/acpgw/ -run TestAPISchemaCommitted\n"+
			"  cd desk && DUN_UPDATE_GOLDEN=1 TZ=UTC npx vitest run src/gql/gen.test.ts\n"+
			"the build's:\n%s", apiSchemaFile, sdl)
	}
}

// The ops' REST paths are not served: /api/ passes gat's routes only, and
// the bare /model is the old route's.
func TestAPIServesNoRESTOp(t *testing.T) {
	t.Parallel()
	s := NewServer(Config{}, "tok", t.Logf)
	if code, b := apiCall(t, s, http.MethodGet, "/api/model", ""); code != http.StatusNotFound {
		t.Fatalf("GET /api/model: %d %s; want 404", code, b)
	}
}

// gate refuses /api/ without the token, as every host-scoped route.
func TestAPIGated(t *testing.T) {
	t.Parallel()
	s := NewServer(Config{}, "tok", t.Logf)
	r := httptest.NewRequest(http.MethodPost, "/api/graphql", strings.NewReader(`{"query":"{model{epoch}}"}`))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d; want 401", w.Code)
	}
}

type gqlAnswer struct {
	Data   map[string]json.RawMessage `json:"data"`
	Errors []struct {
		Message    string         `json:"message"`
		Extensions map[string]any `json:"extensions"`
	} `json:"errors"`
}

// modelDoc is the desk's document (desk/src/model/model.graphql), every
// field of the answer.
const modelDoc = `query Model($since: Long, $epoch: String) { dun { v1 { model(since: $since, epoch: $epoch) {
  host schema epoch seq snapshot sidebar
  records { ...Rec }
  deltas { seq gone put { ...Rec } }
} } } }
fragment P on dun_Principal { kind id host name }
fragment Rec on dun_Record { id host type kind version owner { ...P } by { ...P } at source body access { ...P } state
  pending { kind what by { ...P } at op error } }`

// gql posts one document (or, with a JSON array body, gat's batch) to
// path and decodes the answers.
func gql(t *testing.T, hs *httptest.Server, path, body string) []gqlAnswer {
	t.Helper()
	code, b := postJSON(t, hs.URL+path, body)
	if code != http.StatusOK {
		t.Fatalf("POST %s: %d %s", path, code, b)
	}
	if bytes.HasPrefix(bytes.TrimSpace(b), []byte("[")) {
		var out []gqlAnswer
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("POST %s: %v: %s", path, err, b)
		}
		return out
	}
	var one gqlAnswer
	if err := json.Unmarshal(b, &one); err != nil {
		t.Fatalf("POST %s: %v: %s", path, err, b)
	}
	return []gqlAnswer{one}
}

func modelVars(since uint64, epoch string) string {
	b, _ := json.Marshal(map[string]any{"query": modelDoc, "variables": map[string]any{"since": since, "epoch": epoch}})
	return string(b)
}

// modelOf is the model field of a gql answer, as /model's JSON: gat
// sends a Long (seq, schema, version) as a decimal string.
func modelOf(t *testing.T, a gqlAnswer) map[string]any {
	t.Helper()
	if len(a.Errors) > 0 {
		t.Fatalf("errors: %+v", a.Errors)
	}
	var d struct {
		Dun struct {
			V1 struct {
				Model map[string]any `json:"model"`
			} `json:"v1"`
		} `json:"dun"`
	}
	b, _ := json.Marshal(a.Data)
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return longsAsNumbers(dropNulls(d.Dun.V1.Model)).(map[string]any)
}

// dropNulls removes the null fields GraphQL sends for what /model omits.
func dropNulls(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			if e != nil {
				out[k] = dropNulls(e)
			}
		}
		return out
	case []any:
		for i := range x {
			x[i] = dropNulls(x[i])
		}
	}
	return v
}

func longsAsNumbers(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if s, ok := e.(string); ok && (k == "seq" || k == "schema" || k == "version") {
				var n float64
				if err := json.Unmarshal([]byte(s), &n); err == nil {
					x[k] = n
				}
				continue
			}
			x[k] = longsAsNumbers(e)
		}
	case []any:
		for i := range x {
			x[i] = longsAsNumbers(x[i])
		}
	}
	return v
}

func asJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return dropNulls(m).(map[string]any)
}

// atOneSeq reads a pair of model answers until both are of one seq, and
// returns that pair. The gateway source moves while the test reads
// (owner-1's run: the queue starts it, its turns run, the side bar's
// facts follow), and a pair read across a change differs by it.
func atOneSeq(t *testing.T, what string, read func() (a, b map[string]any)) (map[string]any, map[string]any) {
	t.Helper()
	var a, b map[string]any
	testwait.Until(t, what+" at one seq", 0, func() bool {
		a, b = read()
		return a["seq"] == b["seq"]
	})
	return a, b
}

// The query model answers what GET /model answers, a snapshot and the
// deltas after a seq, at /api/graphql and /h/<this host>/api/graphql;
// two documents in one POST (gat's JSON-array batch) get two answers.
func TestAPIModelIsGETModel(t *testing.T) {
	oldPut := modelPutDelay
	modelPutDelay = 10 * time.Millisecond
	t.Cleanup(func() { modelPutDelay = oldPut })
	dir, err := os.MkdirTemp("", "dund")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "dund.sock")
	realDund(t, sock)
	s, hs := tasksServer(t, 1)
	s.Home = t.TempDir()
	s.msg.dund = func() string { return sock }
	d := dial(t, hs)
	if g, _ := d.until("initialize answer", isResponse(d.request("initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": map[string]any{"_meta": map[string]any{capSessions: true}}}))); g.Error != nil {
		t.Fatalf("initialize: %s", g.Error)
	}
	s.startModel()
	caller := "fake:" + d.newSessionIn(t.TempDir())
	if _, err := createJSON(context.Background(), s.tasks, caller, `{"title":"Tidy the notes"}`); err != nil {
		t.Fatal(err)
	}
	s.modelMark()
	modelNote(t, d, func(a modelPush) bool { return putsChat(a, "owner-1", "") })

	model := func() map[string]any {
		code, _, body := get(t, hs, "/model", nil)
		if code != 200 {
			t.Fatalf("/model: %d %s", code, body)
		}
		return asJSON(t, body)
	}
	var want map[string]any
	for _, path := range []string{"/api/graphql", "/h/" + s.Name + "/api/graphql"} {
		got, w := atOneSeq(t, path+" and /model", func() (map[string]any, map[string]any) {
			return modelOf(t, gql(t, hs, path, modelVars(0, ""))[0]), model()
		})
		if recs, _ := w["records"].([]any); len(recs) == 0 {
			t.Fatalf("/model has no records: %+v", w)
		}
		if !reflect.DeepEqual(got, w) {
			gb, _ := json.Marshal(got)
			wb, _ := json.Marshal(w)
			t.Fatalf("%s: model is not /model's answer:\n got %s\nwant %s", path, gb, wb)
		}
		want = w
	}

	seq, _ := want["seq"].(float64)
	epoch, _ := want["epoch"].(string)
	var batch []gqlAnswer
	got, wantSince := atOneSeq(t, "the batch and /model since", func() (map[string]any, map[string]any) {
		code, _, body := get(t, hs, "/model?since="+itoa(uint64(seq))+"&epoch="+epoch, nil)
		if code != 200 {
			t.Fatalf("/model since: %d %s", code, body)
		}
		batch = gql(t, hs, "/api/graphql", "["+modelVars(0, "")+","+modelVars(uint64(seq), epoch)+"]")
		if len(batch) != 2 {
			t.Fatalf("a batch of two: %d answers", len(batch))
		}
		return modelOf(t, batch[1]), asJSON(t, body)
	})
	if !reflect.DeepEqual(got, wantSince) {
		t.Fatalf("model since in a batch: %+v; want %+v", got, wantSince)
	}
	if got := modelOf(t, batch[0]); got["snapshot"] != true {
		t.Fatalf("model in a batch: %+v", got)
	}
}

// /h/<another host>/api/graphql is relayed to that host's gat by the
// host routing (hosts.go), as every host-scoped route: the far gateway
// answers (here: its dund is not running, the field's error is its 503).
func TestAPIRelayed(t *testing.T) {
	t.Parallel()
	_, deskHS, _, _, logs := twoHosts(t)
	a := gql(t, deskHS, "/h/remote/api/graphql", modelVars(0, ""))[0]
	if len(a.Errors) != 1 || a.Errors[0].Extensions["status"] != float64(http.StatusServiceUnavailable) || !strings.Contains(a.Errors[0].Message, "dund is not running") {
		t.Fatalf("relayed model: %+v", a)
	}
	if code, b := postJSON(t, deskHS.URL+"/h/nohost/api/graphql", modelVars(0, "")); code != http.StatusNotFound {
		t.Fatalf("an unknown host: %d %s", code, b)
	}
	noToken(t, "the log", logs.String())
}

// setupPolicy: in setup mode an op answers 503 unless its metadata says
// setup mode serves it; out of it every op runs.
func TestAPISetupPolicy(t *testing.T) {
	t.Parallel()
	s := NewServer(Config{}, "tok", t.Logf)
	mux := http.NewServeMux()
	api := humago.New(mux, huma.DefaultConfig("t", "1"))
	api.UseMiddleware(s.setupPolicy(api))
	type out struct{ Body struct{ OK bool } }
	ok := func(context.Context, *struct{}) (*out, error) { o := &out{}; o.Body.OK = true; return o, nil }
	huma.Register(api, huma.Operation{OperationID: "plain", Method: http.MethodGet, Path: "/plain"}, ok)
	huma.Register(api, huma.Operation{OperationID: "served", Method: http.MethodGet, Path: "/served",
		Metadata: map[string]any{apiServedInSetup: true}}, ok)
	call := func(p string) int {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		return w.Code
	}
	if call("/plain") != 200 || call("/served") != 200 {
		t.Fatal("out of setup mode an op is refused")
	}
	s.setup.mu.Lock()
	s.setup.require, s.setup.old = true, true // setup mode: an older dund
	s.setup.mu.Unlock()
	if c := call("/plain"); c != http.StatusServiceUnavailable {
		t.Fatalf("in setup mode, an op not marked: %d; want 503", c)
	}
	if c := call("/served"); c != 200 {
		t.Fatalf("in setup mode, an op marked served: %d; want 200", c)
	}
}
