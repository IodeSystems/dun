package acpgw

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/bugreport"
)

type recSink struct {
	mu    sync.Mutex
	filed []bugreport.Report
}

func (r *recSink) Name() string      { return "rec" }
func (r *recSink) Label() string     { return "the test tracker" }
func (r *recSink) Screenshots() bool { return false }
func (r *recSink) Secrets() []string { return nil }
func (r *recSink) File(_ context.Context, rep bugreport.Report) (bugreport.Ref, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.filed = append(r.filed, rep)
	return bugreport.Ref{Issue: "T-1"}, nil
}

// The gateway's /debug/ routes: unavailable with no tracker (the default);
// with one, a report from the token's holder is filed as the gateway's,
// and the token is in no answer, no log and no filed report.
func TestGatewayDebugReports(t *testing.T) {
	t.Parallel()
	const tok = "gateway-token-0123456789abcdef"
	var logs strings.Builder
	var mu sync.Mutex
	s := NewServer(Config{}, tok, func(f string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(&logs, f+"\n", a...)
	})
	s.Name = "carbon"
	hs := httptest.NewServer(s)
	defer hs.Close()
	get := func(path string) (int, string) {
		resp, err := http.Get(hs.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	post := func(path string, auth bool, text string) (int, string) {
		p, _ := json.Marshal(map[string]any{"text": text, "report": map[string]string{"x": "Bearer " + tok}})
		b, _ := json.Marshal(map[string]string{"payload": string(p)})
		req, _ := http.NewRequest(http.MethodPost, hs.URL+path, bytes.NewReader(b))
		if auth {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	if st, b := get("/debug/info"); st != 200 || !strings.Contains(b, `"available":false`) {
		t.Fatalf("info with none: %d %s", st, b)
	}
	if st, _ := post("/debug/report", true, "x"); st != http.StatusNotImplemented {
		t.Fatalf("a report with none: %d", st)
	}
	sink := &recSink{}
	s.SetReporter(sink)
	if st, b := get("/debug/info"); !strings.Contains(b, `"available":true`) || !strings.Contains(b, "the test tracker") {
		t.Fatalf("info: %d %s", st, b)
	}
	if st, _ := post("/debug/report", false, "x"); st != http.StatusUnauthorized {
		t.Fatalf("without the token: %d", st)
	}
	st, b := post("/debug/report", true, "it flashes")
	if st != 200 || len(sink.filed) != 1 || sink.filed[0].Reporter.System != "gateway carbon" {
		t.Fatalf("report: %d %s %+v", st, b, sink.filed)
	}
	all, _ := json.Marshal(sink.filed)
	mu.Lock()
	l := logs.String()
	mu.Unlock()
	if strings.Contains(b, tok) || strings.Contains(l, tok) || strings.Contains(string(all), tok) {
		t.Fatal("the gateway's token left in an answer, a log or a report")
	}
}
