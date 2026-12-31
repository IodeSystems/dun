package acpgw

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/std/testwait"
)

// fakeReleaseEnv makes the test binary write a signed release instead
// (fakeReleaseMain): the e2e's, served by any static server.
const fakeReleaseEnv = "ACPGW_FAKE_RELEASE"

// release is a fake of dun's signed releases, signed with a throwaway key:
// each publish is a manifest whose "dun" is a script running the test
// binary as a fake dun of that version.
type release struct {
	mu    sync.Mutex
	files map[string][]byte
	srv   *httptest.Server
	pub   update.PublicKey
	priv  ed25519.PrivateKey
}

func newRelease(t *testing.T) *release {
	r := &release{files: map[string][]byte{}}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	r.pub.Key, r.priv = pub, priv
	_, _ = rand.Read(r.pub.ID[:])
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		r.mu.Lock()
		b, ok := r.files[q.URL.Path]
		r.mu.Unlock()
		if !ok {
			http.NotFound(w, q)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

// fakeDunScript is a dun that is the test binary's fake agent at version.
func fakeDunScript(exe, version, starts string) string {
	return fmt.Sprintf("#!/bin/sh\n%s=1 %s=dun %s='%s' %s='%s' exec '%s' \"$@\"\n", fakeAgentEnv, fakeNameEnv, fakeVersionEnv, version, fakeStartsEnv, starts, exe)
}

func targzOf(entries map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for n, body := range entries {
		_ = tw.WriteHeader(&tar.Header{Name: n, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// makeRelease is a signed release of a fake dun at version, its archive
// at base/<version>/; mut changes the manifest before it is signed.
func makeRelease(exe, base, version, starts string, priv ed25519.PrivateKey, id [8]byte, mut func(*update.Manifest)) map[string][]byte {
	plat := update.Platform(runtime.GOOS, runtime.GOARCH)
	tb := targzOf(map[string]string{"dun": fakeDunScript(exe, version, starts), "LICENSE": "MIT"})
	sum := sha256.Sum256(tb)
	arch := "/" + version + "/dun_" + plat + ".tar.gz"
	m := update.Manifest{Schema: update.Schema, Version: version, Published: time.Now().UTC().Format(time.RFC3339), Summary: "fake",
		Artifacts: map[string]update.Artifact{"dun": {Version: version, Files: map[string]update.File{plat: {URL: base + arch, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(tb))}}}}}
	if mut != nil {
		mut(&m)
	}
	body, _ := json.MarshalIndent(m, "", "  ")
	return map[string][]byte{
		arch:                         tb,
		"/dun-manifest.json":         body,
		"/dun-manifest.json.minisig": []byte(update.Sign(priv, id, body, "dun "+version+" manifest")),
	}
}

func (r *release) publish(t *testing.T, version, starts string, mut func(*update.Manifest)) {
	exe, _ := os.Executable()
	fs := makeRelease(exe, r.srv.URL, version, starts, r.priv, r.pub.ID, mut)
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, v := range fs {
		r.files[k] = v
	}
}

// fakeReleaseMain writes a signed release of a fake dun to dir for the
// e2e: ACPGW_FAKE_RELEASE_VERSION, its URL (ACPGW_FAKE_RELEASE_URL: where
// dir is served), and the throwaway key's seed in ACPGW_FAKE_RELEASE_SEED
// (made if missing; the public key line beside it, .pub).
func fakeReleaseMain(dir string) {
	version, base, seedFile := os.Getenv("ACPGW_FAKE_RELEASE_VERSION"), os.Getenv("ACPGW_FAKE_RELEASE_URL"), os.Getenv("ACPGW_FAKE_RELEASE_SEED")
	seed, err := os.ReadFile(seedFile)
	if err != nil {
		seed = make([]byte, ed25519.SeedSize+8)
		_, _ = rand.Read(seed)
		_ = os.WriteFile(seedFile, seed, 0o600)
	}
	priv := ed25519.NewKeyFromSeed(seed[:ed25519.SeedSize])
	var pub update.PublicKey
	pub.Key = priv.Public().(ed25519.PublicKey)
	copy(pub.ID[:], seed[ed25519.SeedSize:])
	_ = os.WriteFile(seedFile+".pub", []byte(pub.Line()+"\n"), 0o644)
	exe, _ := os.Executable()
	for p, b := range makeRelease(exe, base, version, os.Getenv(fakeStartsEnv), priv, pub.ID, nil) {
		f := filepath.Join(dir, filepath.FromSlash(p))
		_ = os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, b, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	fmt.Println(pub.Line())
}

func (r *release) managed(t *testing.T, dir, home string) *Managed {
	return &Managed{Dir: dir, Home: home, ManifestURL: r.srv.URL + "/dun-manifest.json", Keys: []update.PublicKey{r.pub},
		Fetch: &update.Fetcher{AllowHTTP: true}, Platform: update.Platform(runtime.GOOS, runtime.GOARCH)}
}

// detGW is a gateway with detection on, over a temp home and PATH.
type detGW struct {
	s  *Server
	hs *httptest.Server
}

func newDetGW(t *testing.T, cfg Config, home, userHome, path string, m *Managed, opts ...func(*Detector)) *detGW {
	t.Helper()
	s := NewServer(cfg, "tok", t.Logf)
	s.Home = home
	d := testDetector(t, home, userHome, path)
	d.Managed = m
	for _, o := range opts {
		o(d)
	}
	s.EnableDetection(context.Background(), d, m)
	g := &detGW{s: s, hs: httptest.NewServer(s)}
	t.Cleanup(g.stop)
	return g
}

func (g *detGW) stop() { g.hs.Close(); g.s.Close() }

func (g *detGW) do(t *testing.T, method, path, body string) (agentsAnswer, int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, g.hs.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	var ans agentsAnswer
	_ = json.Unmarshal(b, &ans)
	return ans, res.StatusCode, string(b)
}

func (g *detGW) agents(t *testing.T) agentsAnswer {
	ans, code, body := g.do(t, "GET", "/agents", "")
	if code != 200 {
		t.Fatalf("/agents: %d %s", code, body)
	}
	return ans
}

func dialAgent(t *testing.T, hs *httptest.Server, agent string) *desk {
	t.Helper()
	u := "ws" + strings.TrimPrefix(hs.URL, "http") + "/a/" + agent + "/acp"
	ws, _, err := websocket.DefaultDialer.Dial(u, http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		t.Fatalf("dial %s: %v", agent, err)
	}
	t.Cleanup(func() { ws.Close() })
	return &desk{t: t, ws: ws}
}

func agentNamed(ans agentsAnswer, id string) (AgentInfo, bool) {
	for _, a := range ans.Agents {
		if a.Name == id {
			return a, true
		}
	}
	return AgentInfo{}, false
}

func waitInstall(t *testing.T, g *detGW) agentsAnswer {
	t.Helper()
	var ans agentsAnswer
	testwait.Until(t, "the install to finish", 0, func() bool {
		ans = g.agents(t)
		return ans.Install != nil && ans.Install.State != "running"
	})
	return ans
}

func headerOf(t *testing.T, home, agent, sid string) logHeader {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, "logs", agent, logFileName(sid)))
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(b), "\n")
	var h logHeader
	if err := json.Unmarshal([]byte(first), &h); err != nil {
		t.Fatal(err)
	}
	return h
}

type rpcErr struct {
	Code    int      `json:"code"`
	Message string   `json:"message"`
	Data    pinError `json:"data"`
}

func errOf(t *testing.T, g got) rpcErr {
	t.Helper()
	var e rpcErr
	if g.Error == nil || json.Unmarshal(g.Error, &e) != nil {
		t.Fatalf("want an error, got %s %s", g.Result, g.Error)
	}
	return e
}

func loadWith(d *desk, sid, cwd string, meta map[string]any) (got, []got) {
	d.t.Helper()
	p := map[string]any{"sessionId": sid, "cwd": cwd, "mcpServers": []any{}}
	if meta != nil {
		p["_meta"] = map[string]any{"dunacp/agent": meta}
	}
	id := d.request("session/load", p)
	return d.until("session/load answer", isResponse(id))
}

// A host with no agent offers to install dun; the install is the signed
// release's, checked; the managed dun is served, the default, pinned by
// its sessions; an update moves the running sessions to it (bridges.go)
// and keeps the previous version for the sessions that are only logs, and
// for a rollback; one removed is "gone", and the desk may go on with the
// default.
func TestManagedDun(t *testing.T) {
	t.Parallel()
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	starts := filepath.Join(t.TempDir(), "starts")
	rel := newRelease(t)
	m := rel.managed(t, filepath.Join(home, "agents"), home)
	g := newDetGW(t, Config{}, home, uh, filepath.Join(uh, "empty"), m)

	ans := g.agents(t)
	if len(ans.Agents) != 0 || ans.Setup == nil || len(ans.Setup.Install) != 1 || ans.Setup.Install[0] != "dun" || len(ans.Setup.Docs) != 3 {
		t.Fatalf("no agents: %+v %+v", ans.Agents, ans.Setup)
	}

	// Refused: unsigned, another key, a bad sha256, a bad size. Nothing is
	// installed, and the desk is told why.
	for _, c := range []struct {
		name string
		mut  func(*update.Manifest)
		post func()
		want string
	}{
		{name: "unsigned", post: func() { rel.mu.Lock(); delete(rel.files, "/dun-manifest.json.minisig"); rel.mu.Unlock() }, want: "404"},
		{name: "another key", post: func() {
			_, priv, _ := ed25519.GenerateKey(rand.Reader)
			rel.mu.Lock()
			rel.files["/dun-manifest.json.minisig"] = []byte(update.Sign(priv, [8]byte{1}, rel.files["/dun-manifest.json"], "dun v0.20.0 manifest"))
			rel.mu.Unlock()
		}, want: "key"},
		{name: "sha256", mut: func(m *update.Manifest) {
			a := m.Artifacts["dun"]
			for p, f := range a.Files {
				f.SHA256 = strings.Repeat("ab", 32)
				a.Files[p] = f
			}
		}, want: "sha256"},
		{name: "size", mut: func(m *update.Manifest) {
			a := m.Artifacts["dun"]
			for p, f := range a.Files {
				f.Size++
				a.Files[p] = f
			}
		}, want: "the manifest says"},
	} {
		rel.publish(t, "v0.20.0", starts, c.mut)
		if c.post != nil {
			c.post()
		}
		if _, code, body := g.do(t, "POST", "/agents/install", `{"kind":"dun"}`); code != 200 {
			t.Fatalf("%s: install: %d %s", c.name, code, body)
		}
		ans := waitInstall(t, g)
		if ans.Install.State != "failed" || !strings.Contains(ans.Install.Error, c.want) {
			t.Fatalf("%s: %+v", c.name, ans.Install)
		}
		if _, _, ok := m.Current(); ok || len(ans.Agents) != 0 {
			t.Fatalf("%s: installed anyway", c.name)
		}
		if left, _ := filepath.Glob(filepath.Join(home, "agents", "dun", "*", "*")); len(left) != 0 {
			t.Fatalf("%s: left %v", c.name, left)
		}
		// state from the bad manifest (another key's) must not block the next
		_ = os.Remove(update.StateFile(home))
	}
	if _, code, _ := g.do(t, "POST", "/agents/install", `{"kind":"claude"}`); code != 400 {
		t.Fatalf("installing claude: %d", code)
	}

	rel.publish(t, "v0.20.0", starts, nil)
	g.do(t, "POST", "/agents/install", `{"kind":"dun"}`)
	ans = waitInstall(t, g)
	md, ok := agentNamed(ans, ManagedDunID)
	if ans.Install.State != "done" || ans.Install.Version != "v0.20.0" || ans.Install.Total == 0 || !ok {
		t.Fatalf("installed: %+v %+v", ans.Install, ans.Agents)
	}
	p20 := filepath.Join(home, "agents", "dun", "v0.20.0", "dun")
	if !md.Default || md.Version != "v0.20.0" || md.Source != SourceManaged || md.Path != p20 || md.Label != "dun v0.20.0 · managed" || ans.Default != ManagedDunID {
		t.Fatalf("the managed dun: %+v", md)
	}
	if fi, err := os.Stat(p20); err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("its file: %v %v", fi, err)
	}

	// A session on it is pinned to that file and version.
	d := dialAgent(t, g.hs, ManagedDunID)
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	if h := headerOf(t, home, ManagedDunID, sid); h.Agent == nil || h.Agent.Version != "v0.20.0" || h.Agent.Path != p20 || h.Agent.ID != ManagedDunID {
		t.Fatalf("the pin: %+v", h.Agent)
	}

	// A second session on it, whose desk leaves: it is only a log when the
	// update comes.
	sidOld := d.newSessionIn(cwd)
	d.promptAll(sidOld, "hello")
	g.stop()
	g = newDetGW(t, Config{}, home, uh, filepath.Join(uh, "empty"), m)
	d = dialAgent(t, g.hs, ManagedDunID)
	d.init()
	if r, _ := d.load(sid, cwd); r.Error != nil {
		t.Fatalf("load: %s", r.Error)
	}

	// The update timer's update: v0.21.0 beside it; the gateway sees it at
	// its next /agents, and the running session moves to it (bridges.go);
	// the one that is only a log stays pinned to v0.20.0.
	rel.publish(t, "v0.21.0", starts, nil)
	if res, err := m.Install(context.Background(), nil); err != nil || !res.Staged || res.Previous != "v0.20.0" {
		t.Fatalf("update: %+v %v", res, err)
	}
	if md, _ := agentNamed(g.agents(t), ManagedDunID); md.Version != "v0.21.0" {
		t.Fatalf("after the update: %+v", md)
	}
	d.promptAll(sid, "hello")
	if h := headerOf(t, home, ManagedDunID, sid); h.Agent.Version != "v0.21.0" {
		t.Fatalf("the running session's pin after the update: %+v", h.Agent)
	}
	sid2 := d.newSessionIn(cwd) // a new one starts on the new version
	if h := headerOf(t, home, ManagedDunID, sid2); h.Agent.Version != "v0.21.0" {
		t.Fatalf("a new session's pin: %+v", h.Agent)
	}
	// A downgrade is refused.
	rel.publish(t, "v0.19.0", starts, nil)
	if _, err := m.Install(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "older") {
		t.Fatalf("downgrade: %v", err)
	}

	// After a restart, the session that was only a log comes back on the
	// version it started on, which is kept as the previous one.
	g.stop()
	g = newDetGW(t, Config{}, home, uh, filepath.Join(uh, "empty"), m)
	d = dialAgent(t, g.hs, ManagedDunID)
	d.init()
	if r, _ := d.load(sidOld, cwd); r.Error != nil {
		t.Fatalf("load on the previous version: %s", r.Error)
	}
	if h := headerOf(t, home, ManagedDunID, sidOld); h.Agent.Version != "v0.20.0" {
		t.Fatalf("pin after the load: %+v", h.Agent)
	}
	sid = sidOld

	// v0.22.0 removes v0.20.0: the session's install is gone. The desk is
	// told, with the default to go on with, and the session is not started
	// on anything else.
	rel.publish(t, "v0.22.0", starts, nil)
	if _, err := m.Install(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p20); err == nil {
		t.Fatal("v0.20.0 was kept")
	}
	g.stop()
	g = newDetGW(t, Config{}, home, uh, filepath.Join(uh, "empty"), m)
	d = dialAgent(t, g.hs, ManagedDunID)
	d.init()
	r, _ := d.load(sid, cwd)
	e := errOf(t, r)
	if e.Code != codeAgentChanged || e.Data.Reason != "gone" || e.Data.Pinned.Version != "v0.20.0" || e.Data.Default == nil || e.Data.Default.ID != ManagedDunID || e.Data.Default.Version != "v0.22.0" {
		t.Fatalf("gone: %+v", e)
	}
	if !strings.Contains(e.Message, "dun v0.20.0 · managed") {
		t.Fatalf("message: %s", e.Message)
	}
	// Going on with the default (here, the same agent as it is now).
	if r, _ := loadWith(d, sid, cwd, map[string]any{"accept": true}); r.Error != nil {
		t.Fatalf("accept: %s", r.Error)
	}
	if h := headerOf(t, home, ManagedDunID, sid); h.Agent.Version != "v0.22.0" {
		t.Fatalf("re-pinned: %+v", h.Agent)
	}
	d.promptAll(sid, "hello")

	// A rollback goes back to v0.21.0.
	if from, to, err := m.Rollback(); err != nil || from != "v0.22.0" || to != "v0.21.0" {
		t.Fatalf("rollback: %s %s %v", from, to, err)
	}
	if md, _ := agentNamed(g.agents(t), ManagedDunID); md.Version != "v0.21.0" {
		t.Fatalf("after the rollback: %+v", md)
	}
}

// A move to the managed dun's new build that cannot start the session
// goes back to the build the session ran: the prompt sent meanwhile is
// answered there, the desk is told why in plain words (no agent's JSON),
// and the session stays pinned to it; the next look does not move it
// toward that build again.
func TestManagedDunMoveThatFailsGoesBack(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ how, cause string }{
		{"exit", "(its process exited)"},
		{"refuse", "(it refused to start)"},
	} {
		t.Run(c.how, func(t *testing.T) {
			t.Parallel()
			managedMoveFails(t, c.how, c.cause)
		})
	}
}

func managedMoveFails(t *testing.T, how, cause string) {
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	starts := filepath.Join(t.TempDir(), "starts")
	rel := newRelease(t)
	m := rel.managed(t, filepath.Join(home, "agents"), home)
	g := newDetGW(t, Config{}, home, uh, filepath.Join(uh, "empty"), m)
	rel.publish(t, "v0.20.0", starts, nil)
	g.do(t, "POST", "/agents/install", `{"kind":"dun"}`)
	if ans := waitInstall(t, g); ans.Install.State != "done" {
		t.Fatalf("install: %+v", ans.Install)
	}
	d := dialAgent(t, g.hs, ManagedDunID)
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")

	// v0.21.0 answers initialize, so the detection serves it, but exits or
	// refuses at session/new and session/load.
	exe, _ := os.Executable()
	plat := update.Platform(runtime.GOOS, runtime.GOARCH)
	script := strings.Replace(fakeDunScript(exe, "v0.21.0", starts), "\n", "\n"+fakeOpenExitsEnv+"="+how+" ", 1)
	tb := targzOf(map[string]string{"dun": script, "LICENSE": "MIT"})
	sum := sha256.Sum256(tb)
	rel.publish(t, "v0.21.0", starts, func(mf *update.Manifest) {
		a := mf.Artifacts["dun"]
		a.Files[plat] = update.File{URL: a.Files[plat].URL, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(tb))}
	})
	rel.mu.Lock()
	rel.files["/v0.21.0/dun_"+plat+".tar.gz"] = tb
	rel.mu.Unlock()
	if res, err := m.Install(context.Background(), nil); err != nil || !res.Staged {
		t.Fatalf("update: %+v %v", res, err)
	}
	if md, _ := agentNamed(g.agents(t), ManagedDunID); md.Version != "v0.21.0" {
		t.Fatalf("after the update: %+v", md)
	}

	seen := d.promptAll(sid, "hello")
	note := ""
	for _, n := range seen {
		if n.Method == noteSessionRestored {
			_, note = restoredOf(n)
		}
	}
	want := "dun was updated to v0.21.0, but the session could not start on it " + cause + ": it went back to dun v0.20.0."
	if note != want {
		t.Fatalf("the desk's note: %q, want %q", note, want)
	}
	if h := headerOf(t, home, ManagedDunID, sid); h.Agent.Version != "v0.20.0" {
		t.Fatalf("the pin after the failed move: %+v", h.Agent)
	}
	if md, _ := agentNamed(g.agents(t), ManagedDunID); md.Version != "v0.21.0" {
		t.Fatalf("a second look: %+v", md)
	}
	d.promptAll(sid, "hello")
	if h := headerOf(t, home, ManagedDunID, sid); h.Agent.Version != "v0.20.0" {
		t.Fatalf("moved toward the failed build again: %+v", h.Agent)
	}
}

// A dun on PATH that changed version under a session: the desk is told,
// and the session moves to another agent (the log goes with it).
func TestPinVersionAndMove(t *testing.T) {
	t.Parallel()
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	other := filepath.Join(uh, "other")
	fakeBin(t, bin, "dun", fakeDunEnv("v0.19.0-27-g9ae9b170", ""))
	fakeBin(t, other, "dun", fakeDunEnv("v0.20.0", ""))
	path := bin + ":" + other
	g := newDetGW(t, Config{}, home, uh, path, nil)
	ans := g.agents(t)
	if len(ans.Agents) != 2 || ans.Agents[0].Name != "dun.local-bin" || !ans.Agents[0].Default || ans.Agents[1].Name != "dun.other" {
		t.Fatalf("agents: %+v", ans.Agents)
	}
	// The default is the person's to choose, and kept.
	if _, code, _ := g.do(t, "POST", "/agents/default", `{"id":"nope"}`); code != 400 {
		t.Fatalf("a default that names no agent: %d", code)
	}
	if a, code, body := g.do(t, "POST", "/agents/default", `{"id":"dun.other"}`); code != 200 || a.Default != "dun.other" || a.Agents[0].Name != "dun.other" {
		t.Fatalf("default: %d %s", code, body)
	}

	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	g.stop()

	// Rebuilt from source: the same file, another version.
	fakeBin(t, bin, "dun", fakeDunEnv("v0.19.0-30-gabcdef12", ""))
	g = newDetGW(t, Config{}, home, uh, path, nil)
	if g.agents(t).Default != "dun.other" {
		t.Fatal("the default was not kept")
	}
	d = dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	r, _ := d.load(sid, cwd)
	e := errOf(t, r)
	if e.Data.Reason != "version" || e.Data.Current == nil || e.Data.Current.Version != "v0.19.0-30-gabcdef12" || e.Data.Default.ID != "dun.other" {
		t.Fatalf("version: %+v", e)
	}
	// Moved to the default: session/load there, from the old agent.
	d2 := dialAgent(t, g.hs, "dun.other")
	d2.init()
	r, seen := loadWith(d2, sid, cwd, map[string]any{"from": "dun.local-bin"})
	if r.Error != nil {
		t.Fatalf("move: %s", r.Error)
	}
	if len(seen) < 3 {
		t.Fatalf("the moved session's replay: %d messages", len(seen))
	}
	if _, err := os.Stat(filepath.Join(home, "logs", "dun.local-bin", logFileName(sid))); err == nil {
		t.Fatal("the log stayed")
	}
	if h := headerOf(t, home, "dun.other", sid); h.Agent == nil || h.Agent.ID != "dun.other" || h.Agent.Version != "v0.20.0" {
		t.Fatalf("pin after the move: %+v", h.Agent)
	}
	d2.promptAll(sid, "hello")
	// A move of a session another agent runs live is refused.
	sid3 := d2.newSessionIn(cwd)
	d3 := dialAgent(t, g.hs, "dun.local-bin")
	d3.init()
	if r, _ := loadWith(d3, sid3, cwd, map[string]any{"from": "dun.other"}); r.Error == nil || !strings.Contains(string(r.Error), "carries on there") {
		t.Fatalf("moving a live session: %s %s", r.Result, r.Error)
	}

	// The install removed and the gateway restarted: its agent is served
	// gone, for its sessions' desks to be told.
	sid4 := d3.newSessionIn(cwd)
	d3.promptAll(sid4, "hello")
	g.stop()
	_ = os.Remove(filepath.Join(bin, "dun"))
	g = newDetGW(t, Config{}, home, uh, path, nil)
	if _, ok := agentNamed(g.agents(t), "dun.local-bin"); ok {
		t.Fatal("a gone agent is offered")
	}
	d = dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	r, _ = d.load(sid4, cwd)
	if e := errOf(t, r); e.Data.Reason != "gone" || e.Data.Default.ID != "dun.other" {
		t.Fatalf("gone: %+v", e)
	}
	id := d.request("session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}})
	if g, _ := d.until("new", isResponse(id)); g.Error == nil {
		t.Fatal("a new session on a gone agent")
	}
}

// A session whose process stopped while idle is woken on the file it
// started on; if that changed, its prompt is refused with the pin error.
func TestPinWake(t *testing.T) {
	oldTick, oldIdle, oldProbe := idleTick, idleIn, probeIdle
	idleTick, idleIn, probeIdle = 30*time.Millisecond, 200*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { idleTick, idleIn, probeIdle = oldTick, oldIdle, oldProbe })
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	fakeBin(t, bin, "dun", fakeDunEnv("v0.19.0", ""))
	g := newDetGW(t, Config{}, home, uh, bin, nil)
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	a := g.s.agent("dun.local-bin")
	waitIdle := func() {
		testwait.Until(t, "the process to stop while idle", 0, func() bool {
			a.mu.Lock()
			defer a.mu.Unlock()
			return a.sessions[sid].proc == nil
		})
	}
	waitIdle()
	d.promptAll(sid, "hello") // woken on the same file
	waitIdle()
	fakeBin(t, bin, "dun", fakeDunEnv("v0.19.1", ""))
	id := d.request("session/prompt", prompt(sid, "hello"))
	r, _ := d.until("prompt answer", isResponse(id))
	if e := errOf(t, r); e.Code != codeAgentChanged || e.Data.Reason != "version" {
		t.Fatalf("wake on a changed file: %+v", e)
	}
	// Accepted: the next process pins it as it is now.
	if r, _ := loadWith(d, sid, cwd, map[string]any{"accept": true}); r.Error != nil {
		t.Fatal(string(r.Error))
	}
	d.promptAll(sid, "hello")
	if h := headerOf(t, home, "dun.local-bin", sid); h.Agent.Version != "v0.19.1" {
		t.Fatalf("re-pinned: %+v", h.Agent)
	}
}

// watchEvery is a newDetGW option: the bridge watcher looks every d.
func watchEvery(d time.Duration) func(*Detector) {
	return func(dt *Detector) { dt.WatchEvery = d }
}
