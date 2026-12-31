package acpgw

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Favorites are kept in the gateway's home, read back by any device, in
// the order put; a list the side bar could not use is refused, and an
// unauthorized request is too.
func TestFavorites(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	do := func(method, body string, auth bool) (int, string) {
		req, _ := http.NewRequest(method, hs.URL+"/favorites", strings.NewReader(body))
		if auth {
			req.Header.Set("Authorization", "Bearer tok")
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, strings.TrimSpace(string(b))
	}
	if c, _ := do("GET", "", false); c != http.StatusUnauthorized {
		t.Fatalf("no token: %d", c)
	}
	if c, b := do("GET", "", true); c != 200 || b != `{"favorites":[]}` {
		t.Fatalf("none yet: %d %s", c, b)
	}
	list := `{"favorites":[{"host":"box","agent":"dun","sessionId":"s2","cwd":"/w/b","title":"B"},{"host":"box","agent":"dun","sessionId":"s1","cwd":"/w/a"}]}`
	if c, b := do("PUT", list, true); c != 200 || b != list {
		t.Fatalf("put: %d %s", c, b)
	}
	if c, b := do("GET", "", true); c != 200 || b != list {
		t.Fatalf("read back, in its order: %d %s", c, b)
	}
	if b, err := os.ReadFile(filepath.Join(s.Home, "favorites.json")); err != nil || string(b) != list {
		t.Fatalf("the file: %v %s", err, b)
	}
	for _, bad := range []string{
		`nope`,
		`{"favorites":[{"host":"box","agent":"dun"}]}`,
		`{"favorites":[{"host":"box","agent":"dun","sessionId":"s1"},{"host":"box","agent":"dun","sessionId":"s1"}]}`,
		`{"favorites":[{"host":"box","agent":"dun","sessionId":"` + strings.Repeat("x", 5000) + `"}]}`,
	} {
		if c, _ := do("PUT", bad, true); c != http.StatusBadRequest {
			t.Fatalf("%.60s: %d", bad, c)
		}
	}
	if c, b := do("GET", "", true); c != 200 || b != list {
		t.Fatalf("a refused put changes nothing: %s", b)
	}
	if c, b := do("PUT", `{"favorites":[]}`, true); c != 200 || b != `{"favorites":[]}` {
		t.Fatalf("emptied: %d %s", c, b)
	}
	if c, _ := do("DELETE", "", true); c != http.StatusMethodNotAllowed {
		t.Fatalf("delete: %d", c)
	}
}
