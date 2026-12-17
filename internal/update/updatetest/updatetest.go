// Package updatetest makes fake dun releases for tests: a throwaway
// minisign key, archives of given binaries, and a manifest signed with the
// key as make release signs one ("dun <version> manifest"), served by an
// httptest server. Nothing here is a real key or a real release.
package updatetest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/update"
)

// Key is a throwaway signing key.
type Key struct {
	Pub  update.PublicKey
	Priv ed25519.PrivateKey
}

// NewKey makes one.
func NewKey() Key {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	var id [8]byte
	_, _ = rand.Read(id[:])
	return Key{update.PublicKey{ID: id, Key: pub}, priv}
}

// File is the key's .pub file, as update.ParseKeys reads it.
func (k Key) File() string {
	return "untrusted comment: minisign public key " + k.Pub.IDString() + "\n" + k.Pub.Line() + "\n"
}

// Server serves path → body and counts the requests.
type Server struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string][]byte
	hits  map[string]int
}

// NewServer starts one; Close it.
func NewServer() *Server {
	s := &Server{files: map[string][]byte{}, hits: map[string]int{}}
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
	return s
}

// Put serves b at path and returns its URL.
func (s *Server) Put(path string, b []byte) string {
	s.mu.Lock()
	s.files[path] = b
	s.mu.Unlock()
	return s.URL + path
}

// Hits is how often path was asked for.
func (s *Server) Hits(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

// ManifestURL is where Publish puts the manifest.
func (s *Server) ManifestURL() string { return s.URL + "/latest/dun-manifest.json" }

// Tarball is a tar.gz of name → content.
func Tarball(entries map[string][]byte) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(body)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

// Release is one release: version, and per artifact ("dun", "dun-acp")
// its version (Version when empty) and its binary for Platform, or its
// archive as published (Archives: a real release's tar.gz, served as it
// is).
type Release struct {
	Version   string
	Platform  string // linux_amd64 when empty
	Binaries  map[string][]byte
	Archives  map[string][]byte
	Versions  map[string]string
	Published time.Time
}

// Manifest builds the release's archives on s and returns its manifest
// (unsigned).
func (r Release) Manifest(s *Server) []byte {
	plat := r.Platform
	if plat == "" {
		plat = "linux_amd64"
	}
	pub := r.Published
	if pub.IsZero() {
		pub = time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	}
	m := update.Manifest{Schema: update.Schema, Version: r.Version, Published: pub.Format(time.RFC3339),
		Summary: "a test release", Artifacts: map[string]update.Artifact{}}
	archives := map[string][]byte{}
	for name, bin := range r.Binaries {
		archives[name] = Tarball(map[string][]byte{name: bin, "LICENSE": []byte("MIT")})
	}
	for name, tb := range r.Archives {
		archives[name] = tb
	}
	for name, tb := range archives {
		url := s.Put("/"+r.Version+"/"+name+"_"+plat+".tar.gz", tb)
		h := sha256.Sum256(tb)
		v := r.Versions[name]
		if v == "" {
			v = r.Version
		}
		m.Artifacts[name] = update.Artifact{Version: v, Files: map[string]update.File{plat: {URL: url, SHA256: hex.EncodeToString(h[:]), Size: int64(len(tb))}}}
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	return b
}

// Publish serves the release's manifest at ManifestURL, signed with k.
func (r Release) Publish(s *Server, k Key) []byte {
	b := r.Manifest(s)
	s.Put("/latest/dun-manifest.json", b)
	s.Put("/latest/dun-manifest.json.minisig", []byte(update.Sign(k.Priv, k.Pub.ID, b, "dun "+r.Version+" manifest")))
	return b
}

// RCPath is where PublishRC serves the beta channel's manifest (as
// sign-release.sh puts it on the rolling prerelease tagged beta-channel).
const RCPath = "/download/beta-channel/dun-manifest.json"

// PublishRC serves the release's manifest at RCPath, signed with k: the
// beta channel's newest.
func (r Release) PublishRC(s *Server, k Key) string {
	b := r.Manifest(s)
	s.Put(RCPath+".minisig", []byte(update.Sign(k.Priv, k.Pub.ID, b, "dun "+r.Version+" manifest")))
	return s.Put(RCPath, b)
}
