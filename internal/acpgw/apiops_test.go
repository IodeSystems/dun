package acpgw

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
)

// opFields sends one document with vars to /api/graphql: dun.v1's
// fields by name (or alias), or the first error's message and status.
func opFields(t *testing.T, hs *httptest.Server, doc string, vars map[string]any) (map[string]json.RawMessage, string, int) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"query": doc, "variables": vars})
	a := gql(t, hs, "/api/graphql", string(b))[0]
	if len(a.Errors) > 0 {
		st, _ := a.Errors[0].Extensions["status"].(float64)
		return nil, a.Errors[0].Message, int(st)
	}
	var d struct {
		V1 map[string]json.RawMessage `json:"v1"`
	}
	if err := json.Unmarshal(a.Data["dun"], &d); err != nil {
		t.Fatalf("%v: %s", err, a.Data["dun"])
	}
	return d.V1, "", http.StatusOK
}

// op is field's value from opFields, or the error.
func op(t *testing.T, hs *httptest.Server, doc string, vars map[string]any, field string) (json.RawMessage, string, int) {
	t.Helper()
	f, msg, code := opFields(t, hs, doc, vars)
	return f[field], msg, code
}

// mustFields is opFields that fails the test on an error.
func mustFields(t *testing.T, hs *httptest.Server, doc string, vars map[string]any) map[string]json.RawMessage {
	t.Helper()
	f, msg, code := opFields(t, hs, doc, vars)
	if msg != "" {
		t.Fatalf("%d %s", code, msg)
	}
	return f
}

// mustOp is op that fails the test on an error.
func mustOp(t *testing.T, hs *httptest.Server, doc string, vars map[string]any, field string) json.RawMessage {
	t.Helper()
	v, msg, code := op(t, hs, doc, vars, field)
	if msg != "" {
		t.Fatalf("%s: %d %s", field, code, msg)
	}
	return v
}

// sameJSON fails unless the op's answer (its fields aliased to the
// route's JSON names) says what the route's body says: a key the route
// left out is null in the op's, and a Long (a decimal string) equals the
// route's number.
func sameJSON(t *testing.T, what string, route []byte, opAns json.RawMessage) {
	t.Helper()
	var r, o any
	if err := json.Unmarshal(route, &r); err != nil {
		t.Fatalf("%s: the route's: %v: %s", what, err, route)
	}
	if err := json.Unmarshal(opAns, &o); err != nil {
		t.Fatalf("%s: the op's: %v: %s", what, err, opAns)
	}
	if d := diffJSON("", r, o); d != "" {
		t.Fatalf("%s: %s\nroute: %s\nop:    %s", what, d, route, opAns)
	}
}

func diffJSON(at string, r, o any) string {
	switch r := r.(type) {
	case map[string]any:
		om, ok := o.(map[string]any)
		if !ok {
			return fmt.Sprintf("%s: route %v, op %v", at, r, o)
		}
		for k, v := range r {
			if d := diffJSON(at+"."+k, v, om[k]); d != "" {
				return d
			}
		}
		for k, v := range om {
			if _, ok := r[k]; !ok && v != nil && v != false && v != "" && v != "0" {
				return fmt.Sprintf("%s.%s: not in the route's, op %v", at, k, v)
			}
		}
		return ""
	case []any:
		ol, ok := o.([]any)
		if !ok || len(ol) != len(r) {
			return fmt.Sprintf("%s: route %v, op %v", at, r, o)
		}
		for i := range r {
			if d := diffJSON(fmt.Sprintf("%s[%d]", at, i), r[i], ol[i]); d != "" {
				return d
			}
		}
		return ""
	case float64:
		switch o := o.(type) {
		case float64:
			if o == r {
				return ""
			}
		case string:
			if n, err := strconv.ParseFloat(o, 64); err == nil && n == r {
				return ""
			}
		}
		return fmt.Sprintf("%s: route %v, op %v", at, r, o)
	default:
		if fmt.Sprint(r) != fmt.Sprint(o) {
			return fmt.Sprintf("%s: route %v, op %v", at, r, o)
		}
		return ""
	}
}

// routeGet is GET path's status and body.
func routeGet(t *testing.T, hs *httptest.Server, path string) (int, []byte) {
	t.Helper()
	code, _, body := get(t, hs, path, nil)
	return code, []byte(body)
}

// The desk's selection of a usage figure, aliased to /usage's names.
const usageFields = `session turn since until rounds prompt cached cache_write: cacheWrite completion cost currency costed mixed costs`

const usageDoc = `query U($session: String!, $turn: Long!, $since: String!, $until: String) { dun { v1 {
  s: usageSession(session: $session) { ` + usageFields + ` }
  r: usageRun(session: $session, turn: $turn) { ` + usageFields + ` }
  p: usagePeriod(since: $since, until: $until) { ` + usageFields + ` }
} } }`

const spendDoc = `fragment F on dun_UsageTotals { ` + usageFields + ` }
fragment C on dun_SpendChat { chat parent own { ...F } all { ...F } }
query S($session: String!, $since: String, $until: String) { dun { v1 {
  c: usageChat(session: $session, since: $since, until: $until) { since until chat parent own { ...F } all { ...F } chats { ...C } }
  h: usageSpend(since: $since, until: $until) { since until total { ...F } contexts { context total { ...F } asks { root agent title total { ...F } chats { ...C } } } }
} } }`

// The usage queries answer what /usage answers, kind for kind, from the
// same functions; a bad argument is the route's 400, an empty required
// one huma's 422.
func TestUsageQueries(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	dir := t.TempDir()
	s.UsageStatsDir = dir
	s.Home = t.TempDir()
	logs := filepath.Join(s.Home, "logs", "fake")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	for sid, cwd := range map[string]string{"a": "/w/one", "b": "/w/two"} {
		h, _ := json.Marshal(logHeader{Version: 1, SessionID: sid, Cwd: cwd})
		if err := os.WriteFile(filepath.Join(logs, logFileName(sid)), append(h, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	l := harness.NewStatsLedger(dir)
	day := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return day.Add(time.Duration(h) * time.Hour) }
	for _, r := range []harness.RoundStat{
		{Time: at(1), Session: "a", Turn: 1, Prompt: 100, Cached: 40, Completion: 10, Cost: 0.5, Currency: "USD", Costed: true},
		{Time: at(2), Session: "a", Turn: 2, Child: "child#1", Prompt: 20, CacheWrite: 5, Completion: 2, Cost: 0.25, Currency: "USD", Costed: true},
		{Time: at(3), Session: "b", Turn: 1, Prompt: 30, Completion: 3},
		{Time: at(4), Session: "b", Turn: 1, Prompt: 40, Completion: 4, Cost: 3, Currency: "EUR", Costed: true},
		{Time: at(5), Session: "a", Turn: 2, Prompt: 5, Completion: 1, Cost: 1, Currency: "EUR", Costed: true},
	} {
		if err := l.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	since, until := day.Format(time.RFC3339), day.Add(24*time.Hour).Format(time.RFC3339)
	f := mustFields(t, hs, usageDoc, map[string]any{"session": "a", "turn": 2, "since": since, "until": until})
	for alias, q := range map[string]string{
		"s": "kind=session&session=a",
		"r": "kind=run&session=a&turn=2",
		"p": url.Values{"kind": {"period"}, "since": {since}, "until": {until}}.Encode(),
	} {
		code, body := routeGet(t, hs, "/usage?"+q)
		if code != http.StatusOK {
			t.Fatalf("/usage?%s: %d %s", q, code, body)
		}
		sameJSON(t, q, body, f[alias])
	}

	for _, win := range []url.Values{{"since": {since}, "until": {until}}, {}} {
		vars := map[string]any{"session": "a"}
		if len(win) > 0 {
			vars["since"], vars["until"] = since, until
		}
		f := mustFields(t, hs, spendDoc, vars)
		for alias, kind := range map[string]string{"c": "chat", "h": "spend"} {
			q := url.Values{"kind": {kind}, "session": {"a"}, "since": win["since"], "until": win["until"]}
			if kind == "spend" {
				q.Del("session")
			}
			code, body := routeGet(t, hs, "/usage?"+q.Encode())
			if code != http.StatusOK {
				t.Fatalf("/usage?%s: %d %s", q.Encode(), code, body)
			}
			sameJSON(t, q.Encode(), body, f[alias])
		}
	}

	// An empty required argument: huma's own refusal, 422, before the
	// function (gwag v2.14.1: its fast path drops an empty query value, as
	// huma does); the route's is 400.
	if _, msg, code := op(t, hs, `query($s: String!) { dun { v1 { usageSession(session: $s) { rounds } } } }`, map[string]any{"s": ""}, "usageSession"); code != http.StatusUnprocessableEntity || !strings.Contains(msg, "query.session") {
		t.Errorf("usageSession with no session: %d %q", code, msg)
	}
	// A bad argument: the route's 400, in its words.
	for _, c := range []struct {
		doc   string
		vars  map[string]any
		field string
		route string
	}{
		{`query { dun { v1 { usageRun(session: "a", turn: 0) { rounds } } } }`, nil, "usageRun", "kind=run&session=a&turn=0"},
		{`query { dun { v1 { usagePeriod(since: "not-a-time") { rounds } } } }`, nil, "usagePeriod", "kind=period&since=not-a-time"},
		{`query { dun { v1 { usageChat(session: "a", since: "x") { chat } } } }`, nil, "usageChat", "kind=chat&session=a&since=x"},
		{`query { dun { v1 { usageSpend(since: "2026-12-23T00:00:00Z", until: "2026-12-22T00:00:00Z") { since } } } }`, nil, "usageSpend", "kind=spend&since=2026-12-23T00:00:00Z&until=2026-12-22T00:00:00Z"},
	} {
		_, msg, code := op(t, hs, c.doc, c.vars, c.field)
		rc, rb := routeGet(t, hs, "/usage?"+c.route)
		if code != http.StatusBadRequest || rc != http.StatusBadRequest || msg != strings.TrimSpace(string(rb)) {
			t.Errorf("%s: op %d %q; route %d %q", c.field, code, msg, rc, rb)
		}
	}
}

// updatesFrag is every field of an UpdatesAnswer (the desk's
// updates.graphql).
const updatesFrag = `
fragment U on dun_UpdatesAnswer { checked next error release beta unstable noBeta noUnstable summary available
  self { current latest state auto every lastCheck lastError lastLog lastLogAt command note canRun release channel canChannel }
  installs { id label path origin revision modified srcDir current latest state channel canChannel action command note autoEligible auto
    run { at state from to error note auto done total prev channel } } }`

const updatesDoc = `query { dun { v1 { updates { ...U } } } }` + updatesFrag

// The session-admin mutations do what their ACP methods do (archive.go,
// loops.go): archive lets the session go and tells its desks, unarchive
// clears it, stopLoop stops its loop; deleteSession's mark reaches every
// desk on the session (an in-process caller: no desk is left out).
func TestSessionAdminMutations(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	d1, d2 := dial(t, hs), dial(t, hs)
	d1.init()
	d2.init()
	cwd := t.TempDir()
	sid := d1.newSessionIn(cwd)
	d1.promptAll(sid, "hello")
	if g, _ := d2.load(sid, cwd); g.Error != nil {
		t.Fatalf("the second desk's load: %s", g.Error)
	}
	ref := func(sid string) map[string]any {
		return map[string]any{"b": map[string]any{"agent": "fake", "sessionId": sid}}
	}

	// stopLoop: the loop stops; a second finds none.
	gwTool(s, sid, "dun_loop", map[string]any{"prompt": "echo looped", "every": "5m"})
	stopLoop := `mutation($b: dun_SessionRefInput!) { dun { v1 { stopLoop(body: $b) { stopped } } } }`
	if v := mustFields(t, hs, stopLoop, ref(sid))["stopLoop"]; string(v) != `{"stopped":true}` || s.loops.info("fake", sid) != nil {
		t.Fatalf("stopLoop: %s, the loop %+v", v, s.loops.info("fake", sid))
	}
	if v := mustFields(t, hs, stopLoop, ref(sid))["stopLoop"]; string(v) != `{"stopped":false}` {
		t.Fatalf("stopLoop again: %s", v)
	}

	// archiveSession: a reason is required, in the method's words.
	archive := `mutation($b: dun_SessionArchiveInput!) { dun { v1 { archiveSession(body: $b) { archived { reason note at } reviewing reviewError } } } }`
	bad := map[string]any{"b": map[string]any{"agent": "fake", "sessionId": sid, "reason": "finished"}}
	var rpcErr struct{ Message string }
	_ = json.Unmarshal(d1.archive(map[string]any{"sessionId": sid, "reason": "finished"}).Error, &rpcErr)
	if _, msg, code := op(t, hs, archive, bad, "archiveSession"); code != 400 || msg != rpcErr.Message {
		t.Fatalf("an unknown reason: %d %q; the method's %q", code, msg, rpcErr.Message)
	}
	v := mustFields(t, hs, archive, map[string]any{"b": map[string]any{"agent": "fake", "sessionId": sid, "reason": "Done", "note": "  shipped \n it "}})["archiveSession"]
	var ans archiveAnswer
	if json.Unmarshal(v, &ans) != nil || ans.Archived.Reason != "done" || ans.Archived.Note != "shipped it" || ans.Archived.At.IsZero() {
		t.Fatalf("archiveSession: %s", v)
	}
	for i, d := range []*desk{d1, d2} {
		if m, _ := d.until("the archive's mark", isMethod(noteMark)); !strings.Contains(string(m.Params), `"reason":"done"`) {
			t.Fatalf("desk %d's mark: %s", i+1, m.Params)
		}
	}
	if gwHolds(s, sid) {
		t.Fatal("the gateway still holds an archived session")
	}
	if r := markedRow(s, sid); r == nil || r.Archived == nil || r.Archived.Reason != "done" {
		t.Fatalf("the row: %+v", r)
	}

	// unarchiveSession.
	unarchive := `mutation($b: dun_SessionRefInput!) { dun { v1 { unarchiveSession(body: $b) { unarchived } } } }`
	if v := mustFields(t, hs, unarchive, ref(sid))["unarchiveSession"]; string(v) != `{"unarchived":true}` {
		t.Fatalf("unarchiveSession: %s", v)
	}
	if r := markedRow(s, sid); r == nil || r.Archived != nil {
		t.Fatalf("the row after unarchive: %+v", r)
	}

	// deleteSession on a session both desks hold: both get the mark.
	other := d1.newSessionIn(cwd)
	d1.promptAll(other, "hello")
	if g, _ := d2.load(other, cwd); g.Error != nil {
		t.Fatalf("the second desk's load: %s", g.Error)
	}
	if v := mustFields(t, hs, `mutation($b: dun_SessionRefInput!) { dun { v1 { deleteSession(body: $b) { deleted } } } }`, ref(other))["deleteSession"]; string(v) != `{"deleted":true}` {
		t.Fatalf("deleteSession: %s", v)
	}
	for i, d := range []*desk{d1, d2} {
		if m, _ := d.until("the delete's mark", isMethod(noteMark)); !strings.Contains(string(m.Params), `"deleted":true`) || !strings.Contains(string(m.Params), other) {
			t.Fatalf("desk %d's mark: %s", i+1, m.Params)
		}
	}
	if gwHolds(s, other) || markedRow(s, other) != nil {
		t.Fatal("a deleted session survived")
	}
	if _, err := os.Stat(filepath.Join(s.Home, "logs", "fake", logFileName(other))); !os.IsNotExist(err) {
		t.Fatalf("the log is still there: %v", err)
	}
	if markedRow(s, sid) == nil {
		t.Fatal("the other session went too")
	}
}
