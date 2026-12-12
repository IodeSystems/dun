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

	"github.com/iodesystems/dun/internal/dund"
)

// remove sends a DELETE with the desk's token (h "-" sends none).
func remove(t *testing.T, hs *httptest.Server, path, h string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("DELETE", hs.URL+path, nil)
	if h != "-" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimPrefix(h, "Bearer "))
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(b)
}

func decodeDevices(t *testing.T, body string) []deviceInfo {
	t.Helper()
	var ans struct {
		Devices []deviceInfo `json:"devices"`
	}
	if err := json.Unmarshal([]byte(body), &ans); err != nil {
		t.Fatalf("the device list: %v: %s", err, body)
	}
	return ans.Devices
}

// Removing a device in the app cuts that device off from the host, and
// the list then shows the remaining devices with their last use.
func TestRemoveDeviceCutsAccessAndDeviceListShowsRemainingWithLastUse(t *testing.T) {
	dir := t.TempDir()
	phone, err := dund.CreateAPIToken(dir, "phone")
	if err != nil {
		t.Fatal(err)
	}
	laptop, err := dund.CreateAPIToken(dir, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	srv, hs := gateway(t, "desk", "tok", nil)
	srv.DundDir = dir

	// Both devices reach the host; the list shows them both.
	if !dund.CheckAPITokenFile(dir, phone) || !dund.CheckAPITokenFile(dir, laptop) {
		t.Fatal("a made device does not reach the host")
	}
	code, _, body := get(t, hs, "/devices", nil)
	if code != http.StatusOK {
		t.Fatalf("the device list: %d %s", code, body)
	}
	if devs := decodeDevices(t, body); len(devs) != 2 || devs[0].Name != "laptop" || devs[1].Name != "phone" {
		t.Fatalf("the device list: %+v", devs)
	}
	// The user removes a device in the app.
	if code, body := remove(t, hs, "/devices/phone", "Bearer tok"); code != http.StatusOK {
		t.Fatalf("remove: %d %s", code, body)
	}

	// That device can no longer reach the host: its token is gone from
	// the store every check reads.
	if dund.CheckAPITokenFile(dir, phone) {
		t.Fatal("the removed device still reaches the host")
	}

	// The list shows the remaining device with its last use.
	code, _, body = get(t, hs, "/devices", nil)
	if code != http.StatusOK {
		t.Fatalf("the device list after removal: %d %s", code, body)
	}
	devs := decodeDevices(t, body)
	if len(devs) != 1 || devs[0].Name != "laptop" {
		t.Fatalf("the device list after removal: %+v", devs)
	}
	if devs[0].LastUsed.IsZero() {
		t.Fatal("the remaining device's last use is not shown")
	}

	// Removing it again is a miss; an unauthenticated removal is refused.
	if code, body := remove(t, hs, "/devices/phone", "Bearer tok"); code != http.StatusNotFound {
		t.Fatalf("remove twice: %d %s", code, body)
	}
	if code, body := remove(t, hs, "/devices/laptop", "-"); code != http.StatusUnauthorized {
		t.Fatalf("remove without a token: %d %s", code, body)
	}
	if !dund.CheckAPITokenFile(dir, laptop) {
		t.Fatal("the refused removal cut the device off")
	}
}

// Removing the old host system in the app removes its access: the row is
// gone from the list and from the file a later gateway load reads, so
// nothing addresses that system through this gateway again.
func TestRemoveOldHostSystemRevokesItsAccessPerTheDesign(t *testing.T) {
	home := t.TempDir()
	_, remoteHS := gateway(t, "remote", remoteTok, nil)
	desk, deskHS := gateway(t, "desk", "tok", nil)
	desk.Home = home

	// The account has an old host system and the new one that replaced
	// it; both are in hosts.json, as the file is loaded from.
	f := HostsFile{Hosts: map[string]HostConfig{
		"old": {URL: remoteHS.URL, Token: remoteTok},
		"new": {URL: remoteHS.URL, Token: remoteTok},
	}}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(home, "hosts.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := desk.SetHosts(f.Hosts); err != nil {
		t.Fatal(err)
	}

	// The user removes the old host system in the app.
	if code, body := remove(t, deskHS, "/hosts/old", "Bearer tok"); code != http.StatusOK {
		t.Fatalf("remove: %d %s", code, body)
	}

	// Its access is gone: the list carries only the new system, the file
	// carries only it (a restart reads the file), and the gateway's relay
	// set no longer holds the old row.
	if code, _, body := get(t, deskHS, "/hosts", nil); code != http.StatusOK || strings.Contains(body, `"old"`) {
		t.Fatalf("the host list after removal: %d %s", code, body)
	}
	if hosts, err := LoadHosts(p); err != nil || len(hosts) != 1 {
		t.Fatalf("hosts.json after removal: %v %v", hosts, err)
	} else if _, ok := hosts["new"]; !ok {
		t.Fatalf("hosts.json after removal: %v", hosts)
	}
	desk.mu.Lock()
	_, still := desk.remotes["old"]
	desk.mu.Unlock()
	if still {
		t.Fatal("the gateway still relays to the removed system")
	}

	// Removing a system that is not there is a miss.
	if code, body := remove(t, deskHS, "/hosts/old", "Bearer tok"); code != http.StatusNotFound {
		t.Fatalf("remove twice: %d %s", code, body)
	}
}

// More than one system per app: each system in the app's list is handled
// individually — its own reachability, its own removal, leaving the
// others untouched.
func TestAppHandlesMoreThanOneSystemIndividuallyPerTheDesign(t *testing.T) {
	home := t.TempDir()
	_, liveHS := gateway(t, "live", remoteTok, nil)
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close() // a system that is down
	desk, deskHS := gateway(t, "desk", "tok", nil)
	desk.Home = home

	f := HostsFile{Hosts: map[string]HostConfig{
		"live": {URL: liveHS.URL, Token: remoteTok},
		"dead": {URL: dead.URL, Token: "x"},
	}}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(home, "hosts.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := desk.SetHosts(f.Hosts); err != nil {
		t.Fatal(err)
	}

	// The list handles each system individually: the live one reachable
	// with its agents, the dead one with its failure.
	code, _, body := get(t, deskHS, "/hosts", nil)
	if code != http.StatusOK {
		t.Fatalf("the host list: %d %s", code, body)
	}
	var ans struct {
		Hosts []HostStatus `json:"hosts"`
	}
	if err := json.Unmarshal([]byte(body), &ans); err != nil {
		t.Fatal(err)
	}
	live, foundDead, liveOK, deadOK := false, false, false, false
	for _, h := range ans.Hosts {
		switch h.Name {
		case "live":
			live, liveOK = true, h.Reachable && len(h.Agents) > 0
		case "dead":
			foundDead, deadOK = true, !h.Reachable && h.Error != ""
		}
	}
	if !live || !foundDead || !liveOK || !deadOK {
		t.Fatalf("the systems are not handled individually: %+v", ans.Hosts)
	}

	// The user manages the dead one: it is removed on its own, the live
	// system stays reachable and still relays.
	if code, body := remove(t, deskHS, "/hosts/dead", "Bearer tok"); code != http.StatusOK {
		t.Fatalf("remove: %d %s", code, body)
	}
	if code, _, body := get(t, deskHS, "/hosts", nil); code != http.StatusOK || strings.Contains(body, `"dead"`) {
		t.Fatalf("the host list after removal: %d %s", code, body)
	}
	code, _, body = get(t, deskHS, "/h/live/agents", nil)
	if code != http.StatusOK || !strings.Contains(body, `"fake"`) {
		t.Fatalf("the live system after its sibling's removal: %d %s", code, body)
	}
}
