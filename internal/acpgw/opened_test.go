package acpgw

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// What the person opened from a chat is kept on the gateway, for every
// device of theirs and across a restart; a list the desk could not use (an
// entry without its chat or key, one twice a chat) is refused.
func TestOpenedKept(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	put := func(hs *httptest.Server, body string) int {
		req, _ := http.NewRequest("PUT", hs.URL+"/opened", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	s1, hs1 := newTestServer(t)
	s1.Home = home
	if code, _, body := get(t, hs1, "/opened", nil); code != 200 || strings.TrimSpace(body) != `{"opened":[]}` {
		t.Fatalf("none yet: %d %s", code, body)
	}
	if c := put(hs1, `{"opened":[{"chat":"hz/fake/s1","key":"file:/w/a.md","kind":"file","name":"a.md","host":"hz","made":"refers to","at":"2026-12-26T10:00:00Z"},{"chat":"hz/fake/s2","key":"file:/w/a.md"}]}`); c != 200 {
		t.Fatalf("put: %d", c)
	}
	for what, body := range map[string]string{
		"twice":    `{"opened":[{"chat":"c","key":"k"},{"chat":"c","key":"k"}]}`,
		"no key":   `{"opened":[{"chat":"c"}]}`,
		"no chat":  `{"opened":[{"key":"k"}]}`,
		"long":     `{"opened":[{"chat":"c","key":"` + strings.Repeat("x", 5000) + `"}]}`,
		"not json": `opened`,
	} {
		if c := put(hs1, body); c != 400 {
			t.Errorf("%s: %d", what, c)
		}
	}
	s2, hs2 := newTestServer(t)
	s2.Home = home
	code, _, body := get(t, hs2, "/opened", nil)
	var f openedFile
	if code != 200 || json.Unmarshal([]byte(body), &f) != nil || len(f.Opened) != 2 || f.Opened[0].Name != "a.md" || f.Opened[0].Made != "refers to" || f.Opened[1].Chat != "hz/fake/s2" {
		t.Fatalf("after a restart: %d %s", code, body)
	}
	if code, _, _ := get(t, hs2, "/opened", http.Header{"Authorization": {"Bearer nope"}}); code == 200 {
		t.Fatalf("without the token: %d", code)
	}
}
