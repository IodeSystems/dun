package update

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testfixture"
)

// Real minisign output (from github.com/jedisct1/go-minisign's tests): the
// verifier agrees with the minisign CLI on both signature kinds.
func TestMinisign_RealVectors(t *testing.T) {
	pk, err := ParsePublicKey("RWQf6LRCGA9i53mlYecO4IzT51TGPpvWucNSCh1CBM0QTaLn73Y7GFO3")
	if err != nil {
		t.Fatal(err)
	}
	for _, sig := range []string{
		"untrusted comment: signature from minisign secret key\nRWQf6LRCGA9i59SLOFxz6NxvASXDJeRtuZykwQepbDEGt87ig1BNpWaVWuNrm73YiIiJbq71Wi+dP9eKL8OC351vwIasSSbXxwA=\ntrusted comment: timestamp:1635442742\tfile:test\n0YteLgV960ia80vnA/fHbvkyjl/IoP/HNOCaZfrF0CdhAlp7ok+Tpkya+VpWPX5C/Is3q8a/kEDSY7fBmmgJCg==\n",
		"untrusted comment: signature from minisign secret key\nRUQf6LRCGA9i559r3g7V1qNyJDApGip8MfqcadIgT9CuhV3EMhHoN1mGTkUidF/z7SrlQgXdy8ofjb7bNJJylDOocrCo8KLzZwo=\ntrusted comment: timestamp:1635443258\tfile:test\thashed\n/cj37GK60vryibFn+ftOgbCvW9NKhKYgjVpFFQUcWPAnjO23wrvVDTt7cloNC06maoBli9q6qwZDXXoaxweICQ==\n",
	} {
		if _, err := VerifyAny([]byte("test"), sig, []PublicKey{pk}); err != nil {
			t.Errorf("real signature refused: %v", err)
		}
		if _, err := VerifyAny([]byte("tesT"), sig, []PublicKey{pk}); err == nil {
			t.Error("a signature over other bytes verified")
		}
		// The trusted comment is covered by the global signature.
		forged := strings.Replace(sig, "timestamp:16354", "timestamp:26354", 1)
		if _, err := VerifyAny([]byte("test"), forged, []PublicKey{pk}); err == nil {
			t.Error("a changed trusted comment verified")
		}
	}
	if pk.IDString() != "E7620F1842B4E81F" {
		t.Errorf("key id %s", pk.IDString())
	}
}

// The placeholder that release/minisign.pub held before the owner's key is
// no key: a release build carrying it cannot verify anything. The committed
// file is now one real key.
func TestParseKeys_Placeholder(t *testing.T) {
	if _, err := ParseKeys("untrusted comment: PLACEHOLDER - not a key.\nPLACEHOLDER\n"); err == nil {
		t.Fatal("the placeholder parsed as a key")
	}
	b, err := os.ReadFile("../../release/minisign.pub")
	if err != nil {
		t.Fatal(err)
	}
	if keys, err := ParseKeys(string(b)); err != nil || len(keys) != 1 {
		t.Fatalf("release/minisign.pub: %d keys, %v", len(keys), err)
	}
	k := newKey(t)
	keys, err := ParseKeys("untrusted comment: minisign public key\n" + k.pub.Line() + "\n")
	if err != nil || len(keys) != 1 || keys[0].ID != k.pub.ID {
		t.Fatalf("a real key file: %v %v", keys, err)
	}
}

type testKey struct {
	pub  PublicKey
	priv ed25519.PrivateKey
}

func newKey(t *testing.T) testKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var id [8]byte
	_, _ = rand.Read(id[:])
	return testKey{PublicKey{ID: id, Key: pub}, priv}
}

func (k testKey) sign(msg []byte) string {
	return Sign(k.priv, k.pub.ID, msg, "timestamp:1\tfile:dun-manifest.json\thashed")
}

// tarball is a tar.gz with the given entries (name → content); a name
// starting "link:" is a symlink.
func tarball(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if n, ok := strings.CutPrefix(name, "link:"); ok {
			hdr = &tar.Header{Name: n, Linkname: body, Typeflag: tar.TypeSymlink}
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag == tar.TypeReg {
			_, _ = tw.Write([]byte(body))
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func fileFor(url string, b []byte) File {
	h := sha256.Sum256(b)
	return File{URL: url, SHA256: hex.EncodeToString(h[:]), Size: int64(len(b))}
}

// server serves path → body; it counts requests.
type server struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string][]byte
	hits  map[string]int
}

func newServer(t *testing.T) *server {
	s := &server{files: map[string][]byte{}, hits: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		b, ok := s.files[r.URL.Path]
		s.hits[r.URL.Path]++
		s.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *server) put(path string, b []byte) string {
	s.mu.Lock()
	s.files[path] = b
	s.mu.Unlock()
	return s.URL + path
}

var fetch = &Fetcher{AllowHTTP: true}

func TestInstall(t *testing.T) {
	srv := newServer(t)
	dir := t.TempDir()
	dst := filepath.Join(dir, "mcpshell")
	good := tarball(t, map[string]string{"mcpshell": "#!/bin/sh\necho hi\n", "LICENSE": "MIT"})
	f := fileFor(srv.put("/good.tar.gz", good), good)

	if _, err := fetch.Install(context.Background(), f, "mcpshell", dst); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dst)
	st, _ := os.Stat(dst)
	if err != nil || string(b) != "#!/bin/sh\necho hi\n" || st.Mode().Perm() != 0o755 {
		t.Fatalf("installed %q %v %v", b, st.Mode(), err)
	}

	bad := func(name string, f File) {
		t.Helper()
		os.WriteFile(dst, []byte("old"), 0o755)
		_, err := fetch.Install(context.Background(), f, "mcpshell", dst)
		if err == nil || !IsVerify(err) {
			t.Errorf("%s: want a refused check, got %v", name, err)
		}
		if b, _ := os.ReadFile(dst); string(b) != "old" {
			t.Errorf("%s: the target changed", name)
		}
		left, _ := os.ReadDir(dir)
		if len(left) != 1 {
			t.Errorf("%s: temp files left: %v", name, left)
		}
	}
	wrong := f
	wrong.SHA256 = strings.Repeat("0", 64)
	bad("wrong sha256", wrong)
	trunc := good[:len(good)-10]
	short := fileFor(srv.put("/short.tar.gz", trunc), good) // the manifest's size and hash, a short body
	bad("truncated download", short)
	long := f
	long.Size--
	bad("longer than the manifest", long)
	for name, entries := range map[string]map[string]string{
		"path traversal":  {"../mcpshell": "x"},
		"absolute path":   {"/usr/bin/mcpshell": "x"},
		"nested traverse": {"a/../../mcpshell": "x"},
		"symlink":         {"link:mcpshell": "/bin/sh"},
		"missing":         {"other": "x"},
	} {
		tb := tarball(t, entries)
		bad(name, fileFor(srv.put("/"+strings.ReplaceAll(name, " ", "-"), tb), tb))
	}
	// Plain HTTP is refused outside tests.
	if _, err := (&Fetcher{}).Install(context.Background(), f, "mcpshell", dst); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("http download: %v", err)
	}
	// A binary in one directory (name_os_arch/mcpshell) is found.
	nested := tarball(t, map[string]string{"mcpshell_linux_amd64/mcpshell": "nested"})
	if _, err := fetch.Install(context.Background(), fileFor(srv.put("/nested", nested), nested), "mcpshell", dst); err != nil {
		t.Fatal(err)
	}
}

func TestVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"v0.3.0", "v0.4.0", -1}, {"v1.10.0", "v1.9.9", 1}, {"v1.0.0", "v1.0.0", 0},
		{"v1.0.0-rc1", "v1.0.0", -1}, {"v1.0.0+meta", "v1.0.0", 0},
	} {
		a, _ := ParseVersion(c.a)
		b, _ := ParseVersion(c.b)
		if got := a.Compare(b); got != c.want {
			t.Errorf("%s vs %s = %d", c.a, c.b, got)
		}
	}
	// An unstable build is the newest tag plus a dev suffix (Carl
	// 2026-12-17, tools/unstable-version.sh): each sorts above the tag it
	// was built after and below the next.
	order := []string{
		"v0.26.0-beta.900.gfedcba9", // the old tag's name for a build (tools/publish-unstable.sh)
		"v0.26.0-dev.9.gfedcba9",    // a just-cut line, no tag yet
		"v0.26.0-rc.1", "v0.26.0-rc.1.dev.3.g9999999", "v0.26.0-rc.1.dev.10.g0000000",
		"v0.26.0-rc.2", "v0.26.0-rc.2.dev.11.g1a2b3c4", "v0.26.0-rc.10",
		"v0.26.0", "v0.26.1-dev.12.g1a2b3c4", "v0.26.1-dev.100.g0a0a0a0", "v0.26.1-rc.1", "v0.26.1",
	}
	for i := range order {
		for j := range order {
			a, _ := ParseVersion(order[i])
			b, _ := ParseVersion(order[j])
			if got, want := a.Compare(b), cmp.Compare(i, j); got != want {
				t.Errorf("%s vs %s = %d, want %d", order[i], order[j], got, want)
			}
		}
	}
	for _, s := range []string{"dev", "0.3.0", "v0.3", "v01.2.3"} {
		if _, err := ParseVersion(s); err == nil {
			t.Errorf("%q parsed", s)
		}
	}
}

// release is a published release on the test server: its archive and a
// signed manifest at /latest/dun-manifest.json.
type release struct {
	srv     *server
	key     testKey
	version string
	body    string // the dun binary's content
	mut     func(*Manifest)
}

func (r release) publish(t *testing.T) []byte {
	t.Helper()
	tb := tarball(t, map[string]string{"dun": r.body})
	url := r.srv.put("/"+r.version+"/dun_linux_amd64.tar.gz", tb)
	m := Manifest{Schema: Schema, Version: r.version, Published: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339),
		Summary: "faster startup", Artifacts: map[string]Artifact{"dun": {Version: r.version, Files: map[string]File{"linux_amd64": fileFor(url, tb)}}}}
	if r.mut != nil {
		r.mut(&m)
	}
	b, _ := json.Marshal(m)
	r.srv.put("/latest/dun-manifest.json", b)
	r.srv.put("/latest/dun-manifest.json.minisig", []byte(Sign(r.key.priv, r.key.pub.ID, b, "dun "+r.version+" manifest")))
	return b
}

func newUpdater(srv *server, keys []PublicKey, current, exe, home string) *Updater {
	return &Updater{ManifestURL: srv.URL + "/latest/dun-manifest.json", Keys: keys, Current: current,
		Exe: exe, Home: home, Platform: "linux_amd64", Fetch: fetch}
}

func setup(t *testing.T) (*server, testKey, string, string) {
	srv := newServer(t)
	dir, home := t.TempDir(), t.TempDir()
	exe := filepath.Join(dir, "dun")
	os.WriteFile(exe, []byte("v0.3.0 binary"), 0o755)
	return srv, newKey(t), exe, home
}

func TestUpdater_StagesANewBuild(t *testing.T) {
	srv, key, exe, home := setup(t)
	release{srv: srv, key: key, version: "v0.4.0", body: "v0.4.0 binary"}.publish(t)
	u := newUpdater(srv, []PublicKey{key.pub}, "v0.3.0", exe, home)
	res, err := u.Run(context.Background())
	if err != nil || !res.Staged || res.To != "v0.4.0" || res.From != "v0.3.0" || res.Summary != "faster startup" {
		t.Fatalf("%+v %v", res, err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "v0.4.0 binary" {
		t.Fatalf("exe is %q", b)
	}
	// At most daily: a second run within the day fetches nothing.
	hits := srv.hits["/latest/dun-manifest.json"]
	if _, err := u.Run(context.Background()); err != ErrNotDue || srv.hits["/latest/dun-manifest.json"] != hits {
		t.Fatalf("second run: %v, %d fetches", err, srv.hits["/latest/dun-manifest.json"]-hits)
	}
	// A day later it checks again.
	u.Now = func() time.Time { return time.Now().Add(Interval + time.Minute) }
	u.Current = "v0.4.0"
	if res, err := u.Run(context.Background()); err != nil || res.Staged || !res.Checked {
		t.Fatalf("next day: %+v %v", res, err)
	}
}

func TestUpdater_Refuses(t *testing.T) {
	for _, c := range []struct {
		name    string
		version string // the manifest's
		current string
		seen    State
		sign    func(r *release, other testKey)
		want    string
	}{
		{name: "bad signature", version: "v0.4.0", current: "v0.3.0", sign: func(r *release, other testKey) { r.key = other }, want: "does not trust"},
		{name: "downgrade", version: "v0.2.0", current: "v0.3.0", want: "older than this build"},
		{name: "replay of an older manifest", version: "v0.4.0", current: "v0.3.0", seen: State{Version: "v0.5.0"}, want: "older than v0.5.0 seen before"},
		{name: "replay by date", version: "v0.4.0", current: "v0.3.0", seen: State{Published: "2026-12-01T00:00:00Z"}, want: "before one seen"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, key, exe, home := setup(t)
			r := release{srv: srv, key: key, version: c.version, body: "new"}
			if c.sign != nil {
				c.sign(&r, newKey(t))
			}
			r.publish(t)
			if err := saveState(StateFile(home), c.seen); err != nil {
				t.Fatal(err)
			}
			_, err := newUpdater(srv, []PublicKey{key.pub}, c.current, exe, home).Run(context.Background())
			if err == nil || !IsVerify(err) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
			if b, _ := os.ReadFile(exe); string(b) != "v0.3.0 binary" {
				t.Fatalf("exe replaced: %q", b)
			}
		})
	}
	// A tampered manifest body under a good signature.
	srv, key, exe, home := setup(t)
	b := release{srv: srv, key: key, version: "v0.4.0", body: "new"}.publish(t)
	srv.put("/latest/dun-manifest.json", bytes.Replace(b, []byte("v0.4.0"), []byte("v0.9.0"), 1))
	if _, err := newUpdater(srv, []PublicKey{key.pub}, "v0.3.0", exe, home).Run(context.Background()); err == nil || !IsVerify(err) {
		t.Fatalf("tampered manifest: %v", err)
	}
	// The manifest's dun older than this build, in a newer manifest.
	srv, key, exe, home = setup(t)
	release{srv: srv, key: key, version: "v0.4.0", body: "new", mut: func(m *Manifest) {
		a := m.Artifacts["dun"]
		a.Version = "v0.2.0"
		m.Artifacts["dun"] = a
	}}.publish(t)
	if _, err := newUpdater(srv, []PublicKey{key.pub}, "v0.3.0", exe, home).Run(context.Background()); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatalf("downgrade: %v", err)
	}
	// No key (the placeholder): nothing is fetched as trusted.
	if _, err := newUpdater(srv, nil, "v0.3.0", exe, t.TempDir()).Run(context.Background()); err == nil {
		t.Fatal("no key: verified")
	}
}

// Key rotation: release N, signed by K1, endorses K2; release N+1 is signed
// by K2 alone and verifies for a client built with K1 that saw release N. A
// key_next that K1 did not sign is refused.
func TestUpdater_KeyRotation(t *testing.T) {
	srv, k1, exe, home := setup(t)
	k2 := newKey(t)
	release{srv: srv, key: k1, version: "v0.4.0", body: "v0.4.0", mut: func(m *Manifest) {
		m.KeyNext = &Endorsement{Key: k2.pub.Line(), Signature: k1.sign([]byte(k2.pub.Line()))}
	}}.publish(t)
	u := newUpdater(srv, []PublicKey{k1.pub}, "v0.3.0", exe, home)
	if res, err := u.Run(context.Background()); err != nil || !res.Staged {
		t.Fatalf("release N: %+v %v", res, err)
	}
	if st := loadState(StateFile(home)); len(st.Keys) != 1 || st.Keys[0] != k2.pub.Line() {
		t.Fatalf("next key not kept: %+v", st)
	}
	release{srv: srv, key: k2, version: "v0.5.0", body: "v0.5.0", mut: func(m *Manifest) {
		m.Published = time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	}}.publish(t)
	u.Current, u.Now = "v0.4.0", func() time.Time { return time.Now().Add(Interval + time.Minute) }
	if res, err := u.Run(context.Background()); err != nil || !res.Staged || res.To != "v0.5.0" {
		t.Fatalf("release N+1 signed by the next key: %+v %v", res, err)
	}
	// A client that never saw the endorsement does not trust K2.
	if _, err := newUpdater(srv, []PublicKey{k1.pub}, "v0.4.0", exe, t.TempDir()).Run(context.Background()); err == nil {
		t.Fatal("an unendorsed key verified")
	}
	// An endorsement by another key is refused, the whole manifest with it.
	srv2, k1b, exe2, home2 := setup(t)
	rogue := newKey(t)
	release{srv: srv2, key: k1b, version: "v0.4.0", body: "x", mut: func(m *Manifest) {
		m.KeyNext = &Endorsement{Key: rogue.pub.Line(), Signature: rogue.sign([]byte(rogue.pub.Line()))}
	}}.publish(t)
	if _, err := newUpdater(srv2, []PublicKey{k1b.pub}, "v0.3.0", exe2, home2).Run(context.Background()); err == nil || !strings.Contains(err.Error(), "key_next") {
		t.Fatalf("rogue key_next: %v", err)
	}
}

// A manifest of another product signed with the same key is refused before
// its key_next is trusted or any state is written.
func TestUpdater_RefusesOtherProduct(t *testing.T) {
	for _, c := range []struct {
		name, trusted, product string
		wantErr                string
	}{
		{name: "para comment", trusted: "para v9.9.9 manifest", wantErr: `"para v9.9.9 manifest"`},
		{name: "wrong version in comment", trusted: "dun v0.1.0 manifest", wantErr: "not dun"},
		{name: "product field", trusted: "dun v0.4.0 manifest", product: "para", wantErr: `product "para"`},
		{name: "right", trusted: "dun v0.4.0 manifest"},
		{name: "product dun", trusted: "dun v0.4.0 manifest", product: "dun"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, k1, exe, home := setup(t)
			k2 := newKey(t)
			r := release{srv: srv, key: k1, version: "v0.4.0", body: "new", mut: func(m *Manifest) {
				m.Product = c.product
				m.KeyNext = &Endorsement{Key: k2.pub.Line(), Signature: k1.sign([]byte(k2.pub.Line()))}
			}}
			b := r.publish(t)
			srv.put("/latest/dun-manifest.json.minisig", []byte(Sign(k1.priv, k1.pub.ID, b, c.trusted)))
			_, err := newUpdater(srv, []PublicKey{k1.pub}, "v0.3.0", exe, home).Run(context.Background())
			if c.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !IsVerify(err) || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("want %q, got %v", c.wantErr, err)
			}
			if st := loadState(StateFile(home)); len(st.Keys) != 0 || st.Version != "" || st.Published != "" {
				t.Fatalf("state written: %+v", st)
			}
			if b, _ := os.ReadFile(exe); string(b) != "v0.3.0 binary" {
				t.Fatalf("exe replaced: %q", b)
			}
		})
	}
}

func TestFromBuildInfo(t *testing.T) {
	bi := func(path, version string, kv ...string) *debug.BuildInfo {
		b := &debug.BuildInfo{Main: debug.Module{Path: path, Version: version}}
		for i := 0; i+1 < len(kv); i += 2 {
			b.Settings = append(b.Settings, debug.BuildSetting{Key: kv[i], Value: kv[i+1]})
		}
		return b
	}
	for _, c := range []struct {
		bi   *debug.BuildInfo
		want string
	}{
		{bi("github.com/iodesystems/poly-lsp-mcp", "v0.9.2", "CGO_ENABLED", "1"), "go install v0.9.2 (cgo)"},
		{bi("github.com/iodesystems/mcpshell", "v0.1.1-0.20261001-a019fc7+dirty", "vcs.revision", "a019fc7b55", "vcs.modified", "true", "CGO_ENABLED", "0"), "built from a checkout at a019fc7, modified"},
		{bi("github.com/iodesystems/dun", "v0.3.0", "-tags", "release", "vcs.revision", "abc"), "release v0.3.0"},
		{bi("github.com/iodesystems/dun", "(devel)"), "a plain go build, outside version control"},
	} {
		if got := FromBuildInfo(c.bi).String(); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

// The checkout a make install build names, from -ldflags as recorded.
func TestLdflagX(t *testing.T) {
	for flags, want := range map[string]string{
		"-X main.version=v1 -X main.srcDir=/home/u/src/tool": "/home/u/src/tool",
		"-s -w -X=main.srcDir=/a -X main.version=v1":         "/a",
		"-X main.version=v9 -X 'main.srcDir=/the check out'": "/the check out",
		`'-X main.srcDir=/q d' -s`:                           "/q d",
		"-X main.version=v1 -X main.channel=release":         "",
		"-X main.srcDirX=/no":                                "",
		"":                                                   "",
	} {
		if got := ldflagX(flags, "main.srcDir"); got != want {
			t.Errorf("%q: got %q, want %q", flags, got, want)
		}
	}
}

// The build information of each kind of build, as the go command writes
// it (recorded with go version -m from the builds tools/testfixtures made
// before 2026-12-12; the DefaultGODEBUG line left out): a tiny module built
// plain, as a release (-trimpath -tags release), from a git checkout,
// stamped as make install stamps (-ldflags -X main.srcDir, a path with a
// space too: the go command records -ldflags as given, quotes and all),
// and from a modified checkout. Nothing is built to read them.
var recordedBuilds = map[string]string{
	"plain": `go	go1.26.11
path	example.com/tiny
mod	example.com/tiny	(devel)
build	-buildmode=exe
build	-compiler=gc
build	CGO_ENABLED=0
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
`,
	"release": `go	go1.26.11
path	example.com/tiny
mod	example.com/tiny	(devel)
build	-buildmode=exe
build	-compiler=gc
build	-tags=release
build	-trimpath=true
build	CGO_ENABLED=0
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
`,
	"checkout": `go	go1.26.11
path	example.com/tiny
mod	example.com/tiny	v0.0.0-20260101000000-27c8ca637e49
build	-buildmode=exe
build	-compiler=gc
build	CGO_ENABLED=0
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
build	vcs=git
build	vcs.revision=27c8ca637e49cf26bf115cdf0cbb0b4f0b30968a
build	vcs.time=2026-01-01T00:00:00Z
build	vcs.modified=false
`,
	"stamped": `go	go1.26.11
path	example.com/tiny
mod	example.com/tiny	v0.0.0-20260101000000-27c8ca637e49
build	-buildmode=exe
build	-compiler=gc
build	-ldflags="-X main.version=v9 -X 'main.srcDir=/the/checkout'"
build	CGO_ENABLED=0
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
build	vcs=git
build	vcs.revision=27c8ca637e49cf26bf115cdf0cbb0b4f0b30968a
build	vcs.time=2026-01-01T00:00:00Z
build	vcs.modified=false
`,
	"stamped-space": `go	go1.26.11
path	example.com/tiny
mod	example.com/tiny	v0.0.0-20260101000000-27c8ca637e49
build	-buildmode=exe
build	-compiler=gc
build	-ldflags="-X main.version=v9 -X 'main.srcDir=/the check out'"
build	CGO_ENABLED=0
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
build	vcs=git
build	vcs.revision=27c8ca637e49cf26bf115cdf0cbb0b4f0b30968a
build	vcs.time=2026-01-01T00:00:00Z
build	vcs.modified=false
`,
	"modified": `go	go1.26.11
path	example.com/tiny
mod	example.com/tiny	v0.0.0-20260101000000-27c8ca637e49+dirty
build	-buildmode=exe
build	-compiler=gc
build	CGO_ENABLED=0
build	GOARCH=amd64
build	GOOS=linux
build	GOAMD64=v1
build	vcs=git
build	vcs.revision=27c8ca637e49cf26bf115cdf0cbb0b4f0b30968a
build	vcs.time=2026-01-01T00:00:00Z
build	vcs.modified=true
`,
}

func TestFromBuildInfo_Recorded(t *testing.T) {
	of := func(kind string) Origin {
		t.Helper()
		bi, err := debug.ParseBuildInfo(recordedBuilds[kind])
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		return FromBuildInfo(bi)
	}
	if o := of("plain"); o.Kind != GoBuild || o.Module != "example.com/tiny" || o.CGO {
		t.Errorf("plain: %+v", o)
	}
	if o := of("release"); o.Kind != Release {
		t.Errorf("release: %+v", o)
	}
	if o := of("checkout"); o.Kind != Checkout || o.Revision != "27c8ca6" || o.Modified || o.SrcDir != "" {
		t.Errorf("checkout: %+v", o)
	}
	// make install's stamp: the checkout it came from; and the version go
	// stamps from the repository (a pseudo-version, no tag).
	for kind, src := range map[string]string{"stamped": "/the/checkout", "stamped-space": "/the check out"} {
		if o := of(kind); o.SrcDir != src || o.Kind != Checkout || !strings.HasPrefix(o.Version, "v0.0.0-") {
			t.Errorf("%s: %+v", kind, o)
		}
	}
	if o := of("modified"); !o.Modified || !strings.HasSuffix(o.String(), ", modified") {
		t.Errorf("modified checkout: %+v", o)
	}
}

// The real thing, read from the file: a published release reads as a
// release of its version (the pinned v0.22.0, as tools/testfixtures
// fetched and verified it), and this tree's build as a build from its
// checkout (outside version control, a plain go build).
func TestOfFile_RealBinaries(t *testing.T) {
	if testing.Short() {
		t.Skip("reads built binaries")
	}
	o, err := OfFile(testfixture.ReleaseSkip(t, "v0.22.0"))
	if err != nil {
		t.Fatal(err)
	}
	if o.Kind != Release || o.Version != "v0.22.0" || o.Module != "github.com/iodesystems/dun" || o.CGO || o.SrcDir != "" {
		t.Errorf("release v0.22.0: %+v", o)
	}
	if s := o.String(); s != "release v0.22.0" {
		t.Errorf("release v0.22.0 says %q", s)
	}
	if o, err = OfFile(testfixture.Path(t, "dun")); err != nil {
		t.Fatal(err)
	}
	root, err := testfixture.ModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	want := GoBuild
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		want = Checkout
	}
	if o.Kind != want || o.Module != "github.com/iodesystems/dun" || (want == Checkout && len(o.Revision) != 7) {
		t.Errorf("this tree's build: %+v, want %s", o, want)
	}
}
