// Package isolation is "Prove isolation" (docs/relay.md "Isolation:
// proving nothing mixes"): canary strings, and a scan of everything a
// gateway keeps (the files in its home, its log lines, what it recorded of
// its traffic) for them. A system plants a canary; the person switches to
// another system (a navigation that carries nothing) and asks its hosts to
// look for it: it must be nowhere. The integration test
// (isolation_test.go) does the same for two whole systems on one machine.
//
// Pure but for reading files: no state.
package isolation

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Prefix starts every canary.
const Prefix = "dun-canary-"

// New makes a canary: Prefix and 32 random hex, unique by construction.
func New() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return Prefix + hex.EncodeToString(b)
}

// Forms are the ways a canary can be written: as itself, and as the
// base64 (standard and URL) and hex of its bytes, which is how JSON
// carries []byte fields. A scan looks for all of them.
func Forms(c string) []string {
	b := []byte(c)
	return []string{c, base64.StdEncoding.EncodeToString(b), base64.RawStdEncoding.EncodeToString(b),
		base64.RawURLEncoding.EncodeToString(b), hex.EncodeToString(b)}
}

// Finding is a canary found, and where.
type Finding struct {
	Canary string `json:"canary"`
	Where  string `json:"where"` // "file <path from the home>", "log", "record <kind>"
}

// Report is what a scan looked at and what it found.
type Report struct {
	Files   int       `json:"files"`
	Bytes   int64     `json:"bytes"`
	Lines   int       `json:"lines"`
	Records int       `json:"records"`
	Found   []Finding `json:"found"`
	Skipped []string  `json:"skipped,omitempty"` // files it could not read
}

// Bounds of a scan: a file is read up to MaxFile; the whole scan up to
// MaxTotal, then it stops (and says so in Skipped).
const (
	MaxFile  = 64 << 20
	MaxTotal = 1 << 30
)

// Record is one thing a gateway sent or received, kept for a scan.
type Record struct {
	Kind string // e.g. "sys in /_sys/gossip"
	Body []byte
}

// Scan looks for every canary in home's files (symbolic links are not
// followed), in lines, and in records.
func Scan(home string, canaries []string, lines []string, records []Record) Report {
	r := Report{Found: []Finding{}}
	type needle struct {
		canary string
		form   []byte
	}
	var needles []needle
	for _, c := range canaries {
		if c == "" {
			continue
		}
		for _, f := range Forms(c) {
			needles = append(needles, needle{c, []byte(f)})
		}
	}
	found := map[[2]string]bool{}
	look := func(b []byte, where string) {
		for _, n := range needles {
			k := [2]string{n.canary, where}
			if !found[k] && bytes.Contains(b, n.form) {
				found[k] = true
				r.Found = append(r.Found, Finding{Canary: n.canary, Where: where})
			}
		}
	}
	if home != "" {
		_ = filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
			rel, _ := filepath.Rel(home, p)
			if err != nil {
				r.Skipped = append(r.Skipped, rel)
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			if r.Bytes >= MaxTotal {
				r.Skipped = append(r.Skipped, rel+" (the scan's limit)")
				return filepath.SkipAll
			}
			f, err := os.Open(p)
			if err != nil {
				r.Skipped = append(r.Skipped, rel)
				return nil
			}
			b, err := io.ReadAll(io.LimitReader(f, MaxFile))
			_ = f.Close()
			if err != nil {
				r.Skipped = append(r.Skipped, rel)
				return nil
			}
			r.Files++
			r.Bytes += int64(len(b))
			look(b, "file "+filepath.ToSlash(rel))
			return nil
		})
	}
	for _, l := range lines {
		r.Lines++
		look([]byte(l), "log")
	}
	for _, rec := range records {
		r.Records++
		look(rec.Body, "record "+rec.Kind)
	}
	return r
}

// Valid reports whether s is a canary's shape (what the endpoint accepts
// to look for: a canary, never a search of the host's data for anything
// else).
func Valid(s string) bool {
	h, ok := strings.CutPrefix(s, Prefix)
	return ok && len(h) == 32 && strings.Trim(h, "0123456789abcdef") == ""
}
