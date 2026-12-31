package acpgw

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func del(t *testing.T, hs *httptest.Server, path, auth string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("DELETE", hs.URL+path, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(b)
}

// The desk's "Remove from hosts.json" for a dead host: DELETE
// /hosts/<name> rewrites the file without it, keeping the rest (another
// host's token_file, a field this version does not know), and /hosts stops
// listing it at once. Only with the token; never this gateway itself.
func TestRemoveHostFromHostsJSON(t *testing.T) {
	t.Parallel()
	desk, deskHS, _, remoteHS, _ := twoHosts(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "remote.token"), []byte(remoteTok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "hosts.json")
	file := `{"hosts": {"remote": {"url": "` + remoteHS.URL + `", "token_file": "remote.token"}, "down": {"url": "http://127.0.0.1:1", "token": "x"}}, "note": "kept"}`
	if err := os.WriteFile(path, []byte(file), 0o640); err != nil {
		t.Fatal(err)
	}
	hs, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := desk.SetHosts(hs); err != nil {
		t.Fatal(err)
	}
	desk.HostsPath = path

	if c, _ := del(t, deskHS, "/hosts/down", ""); c != http.StatusUnauthorized {
		t.Fatalf("without the token: %d", c)
	}
	if c, _, _ := get(t, deskHS, "/hosts/down", nil); c != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", c)
	}
	if c, _ := del(t, deskHS, "/hosts/desk", "Bearer tok"); c != http.StatusBadRequest {
		t.Fatalf("this gateway itself: %d", c)
	}
	if c, _ := del(t, deskHS, "/hosts/nope", "Bearer tok"); c != http.StatusNotFound {
		t.Fatalf("no such host: %d", c)
	}
	if c, b := del(t, deskHS, "/hosts/down", "Bearer tok"); c != 200 {
		t.Fatalf("remove: %d %s", c, b)
	}
	b, _ := os.ReadFile(path)
	var f struct {
		Hosts map[string]HostConfig `json:"hosts"`
		Note  string                `json:"note"`
	}
	if err := json.Unmarshal(b, &f); err != nil || len(f.Hosts) != 1 || f.Hosts["remote"].TokenFile != "remote.token" || f.Note != "kept" || strings.Contains(string(b), remoteTok) {
		t.Fatalf("hosts.json after: %s %v", b, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 {
		t.Fatalf("its mode: %v", fi.Mode())
	}
	_, _, body := get(t, deskHS, "/hosts?fresh=1", nil)
	var out struct {
		Hosts []HostStatus `json:"hosts"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	if len(out.Hosts) != 2 || out.Hosts[1].Name != "remote" || !out.Hosts[1].Reachable || out.Hosts[0].OS == "" {
		t.Fatalf("/hosts after: %s", body)
	}
	if c, _, _ := get(t, deskHS, "/h/down/agents", nil); c != http.StatusNotFound {
		t.Fatalf("the removed host is still relayed: %d", c)
	}
}
