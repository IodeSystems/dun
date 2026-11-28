// Package render turns an mcp.call result into CLI output: text or JSON on
// stdout, diagnostics on stderr, binary and large content spilled to files.
//
// Result, Block, Resource and File are the wire types of
// internal/mcpx/protocol (docs/mcpx-protocol.md "mcp.call"). A block the
// server already spilled (out_dir) has Path and no payload; render labels
// it from the result's Files and writes nothing.
package render

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

// Result is mcp.call's result.
type Result = protocol.CallResult

// Block is one content block: type text, image, audio, resource or
// resource_link (any other passes through in JSON output).
type Block = protocol.Block

// Resource is an embedded resource: Text or Blob (base64).
type Resource = protocol.Resource

// File is a file the server or render wrote.
type File = protocol.File

// Options control rendering.
type Options struct {
	Tool      string // used in file names
	OutDir    string // spill directory; created 0700
	Threshold int    // text blocks larger than this spill; 0 = DefaultThreshold
	MaxBytes  int    // max decoded size of one binary block; 0 = DefaultMaxBytes
	JSON      bool   // --output json
}

const (
	DefaultThreshold = 16 << 10
	DefaultMaxBytes  = 64 << 20
)

// Output is the rendered result. Write Stdout to stdout, Stderr to stderr,
// exit with Code.
type Output struct {
	Stdout string
	Stderr string
	Files  []File
	Code   int
}

// Render renders res. An error is returned only for rendering failures
// (bad base64, oversized data, file system); a tool isError is an Output
// with Code 1, not an error.
func Render(res Result, o Options) (Output, error) {
	if o.Threshold <= 0 {
		o.Threshold = DefaultThreshold
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = DefaultMaxBytes
	}
	s := &spiller{o: o, server: res.Files}
	var out Output

	var lines []string // text mode, one per block
	hasText := false
	blocks := make([]Block, len(res.Content))
	copy(blocks, res.Content)
	for i := range blocks {
		b := &blocks[i]
		switch b.Type {
		case "text":
			hasText = true
			if b.Path != "" { // spilled by the server
				lines = append(lines, s.label("text", b.MimeType, b.Path))
			} else if len(b.Text) > o.Threshold {
				f, err := s.write("text/plain", []byte(b.Text))
				if err != nil {
					return out, err
				}
				lines = append(lines, label("text", "text/plain", f.Bytes, f.Path))
				b.Text, b.Path = "", f.Path
			} else {
				lines = append(lines, b.Text)
			}
		case "image", "audio":
			if b.Path != "" {
				lines = append(lines, s.label(b.Type, b.MimeType, b.Path))
				break
			}
			raw, err := decode(b.Data, o.MaxBytes)
			if err != nil {
				return out, fmt.Errorf("%s block: %w", b.Type, err)
			}
			f, err := s.write(b.MimeType, raw)
			if err != nil {
				return out, err
			}
			lines = append(lines, label(b.Type, f.Mime, f.Bytes, f.Path))
			b.Data, b.Path = "", f.Path
		case "resource":
			r := b.Resource
			if r == nil {
				lines = append(lines, "[resource]")
				break
			}
			cp := *r
			b.Resource = &cp
			switch {
			case cp.Path != "":
				lines = append(lines, s.label("resource "+cp.URI, cp.MimeType, cp.Path))
			case cp.Blob != "":
				raw, err := decode(cp.Blob, o.MaxBytes)
				if err != nil {
					return out, fmt.Errorf("resource %s: %w", cp.URI, err)
				}
				f, err := s.write(cp.MimeType, raw)
				if err != nil {
					return out, err
				}
				lines = append(lines, label("resource "+cp.URI, f.Mime, f.Bytes, f.Path))
				cp.Blob, cp.Path = "", f.Path
			case len(cp.Text) > o.Threshold:
				mt := cp.MimeType
				if mt == "" {
					mt = "text/plain"
				}
				f, err := s.write(mt, []byte(cp.Text))
				if err != nil {
					return out, err
				}
				lines = append(lines, label("resource "+cp.URI, f.Mime, f.Bytes, f.Path))
				cp.Text, cp.Path = "", f.Path
			default:
				hasText = true
				lines = append(lines, cp.Text)
			}
		case "resource_link":
			lines = append(lines, strings.TrimSpace("[resource_link "+b.URI+" "+b.MimeType+"]"))
		default:
			lines = append(lines, "[unsupported "+b.Type+"]")
		}
	}
	out.Files = append(append([]File(nil), res.Files...), s.files...)

	if res.IsError {
		out.Code = ExitFailure
	}

	if o.JSON {
		doc := res
		doc.Content, doc.Files = blocks, out.Files
		if doc.Content == nil {
			doc.Content = []Block{}
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(doc); err != nil {
			return out, err
		}
		out.Stdout = buf.String()
		if res.IsError {
			out.Stderr = errText(lines)
		}
		return out, nil
	}

	if !hasText && len(res.Structured) > 0 {
		var c bytes.Buffer
		if err := json.Compact(&c, res.Structured); err == nil {
			lines = append(lines, c.String())
		}
	}
	text := strings.Join(lines, "\n")
	if res.IsError {
		out.Stderr = text
		if out.Stderr == "" {
			out.Stderr = "tool error"
		}
		out.Stderr = ensureNL(out.Stderr)
		return out, nil
	}
	out.Stdout = ensureNL(text)
	return out, nil
}

func errText(lines []string) string {
	t := strings.Join(lines, "\n")
	if t == "" {
		t = "tool error"
	}
	return ensureNL(t)
}

func ensureNL(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

// label is `[image image/png 12KB → /path]`.
func label(kind, mt string, n int64, path string) string {
	return fmt.Sprintf("[%s %s %s → %s]", kind, mt, size(n), path)
}

func size(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%dB", n)
	case n < 1<<20:
		return fmt.Sprintf("%dKB", n>>10)
	default:
		return fmt.Sprintf("%.1fMB", float64(n)/(1<<20))
	}
}

// decode base64 with a limit on the decoded size, checked before decoding.
func decode(s string, max int) ([]byte, error) {
	s = strings.TrimSpace(s)
	if len(s)/4*3 > max+3 {
		return nil, fmt.Errorf("data exceeds %d bytes", max)
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		var err2 error
		if raw, err2 = base64.RawStdEncoding.DecodeString(s); err2 != nil {
			return nil, fmt.Errorf("invalid base64: %w", err)
		}
	}
	if len(raw) > max {
		return nil, fmt.Errorf("data exceeds %d bytes", max)
	}
	return raw, nil
}

type spiller struct {
	o      Options
	server []File // the files the server wrote (Result.Files)
	files  []File
	// root, when set (Spill), is where the writes go: OutDir is rel in it.
	root *os.Root
	rel  string
	// lim, when set (Spill), bounds the files and bytes; bytes is the
	// count so far; next is the next name number to try, per extension.
	lim   *Limits
	bytes int64
	next  map[string]int
}

// label labels a block the server spilled to path, its size from the
// server's Files (unknown: no size).
func (s *spiller) label(kind, mt, path string) string {
	for _, f := range s.server {
		if f.Path == path {
			if mt == "" {
				mt = f.Mime
			}
			return label(kind, mt, f.Bytes, path)
		}
	}
	if mt == "" {
		return fmt.Sprintf("[%s → %s]", kind, path)
	}
	return fmt.Sprintf("[%s %s → %s]", kind, mt, path)
}

// write stores data as <tool>-<n>.<ext> in OutDir, never overwriting.
func (s *spiller) write(mt string, data []byte) (File, error) {
	dir := s.o.OutDir
	if dir == "" {
		return File{}, errors.New("out_dir not set: cannot spill content to a file")
	}
	mkdir := func() error { return os.MkdirAll(dir, 0o700) }
	open := func(name string) (*os.File, error) {
		return os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	}
	remove := func(name string) { os.Remove(filepath.Join(dir, name)) }
	if s.root != nil {
		// A path that leaves the root (a symlink out) is ErrOutside.
		escaped := func(err error) error {
			if err != nil && strings.Contains(err.Error(), "escapes") {
				return fmt.Errorf("%w: %v", ErrOutside, err)
			}
			return err
		}
		mkdir = func() error { return escaped(s.root.MkdirAll(s.rel, 0o700)) }
		open = func(name string) (*os.File, error) {
			f, err := s.root.OpenFile(filepath.Join(s.rel, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			return f, escaped(err)
		}
		remove = func(name string) { s.root.Remove(filepath.Join(s.rel, name)) }
	}
	if s.lim != nil {
		if len(s.files)+1 > s.lim.Files || s.bytes+int64(len(data)) > s.lim.Bytes {
			return File{}, fmt.Errorf("%w: at most %d files and %d bytes in one call", ErrTooLarge, s.lim.Files, s.lim.Bytes)
		}
	}
	if err := mkdir(); err != nil {
		return File{}, err
	}
	base := safeName(s.o.Tool)
	ext := extFor(mt)
	if mt == "" {
		mt = "application/octet-stream"
	}
	for n := max(1, s.next[ext]); n < 1<<20; n++ {
		name := fmt.Sprintf("%s-%d%s", base, n, ext)
		p := filepath.Join(dir, name)
		f, err := open(name)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return File{}, err
		}
		_, werr := f.Write(data)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			remove(name)
			return File{}, werr
		}
		rf := File{Path: p, Mime: mt, Bytes: int64(len(data))}
		s.files = append(s.files, rf)
		s.bytes += int64(len(data))
		if s.next == nil {
			s.next = map[string]int{}
		}
		s.next[ext] = n + 1
		return rf, nil
	}
	return File{}, errors.New("no free file name in out_dir")
}

// safeName keeps [A-Za-z0-9_-]; anything else (path separators, dots)
// becomes "_". Empty becomes "mcpx".
func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "mcpx"
	}
	return b.String()
}

var extTable = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif",
	"image/webp": ".webp", "image/svg+xml": ".svg",
	"audio/mpeg": ".mp3", "audio/wav": ".wav", "audio/x-wav": ".wav",
	"audio/ogg": ".ogg", "audio/mp4": ".m4a",
	"application/pdf": ".pdf", "application/json": ".json",
	"text/plain": ".txt", "text/markdown": ".md", "text/html": ".html",
	"text/csv": ".csv",
}

func extFor(mt string) string {
	if mt == "" {
		return ".bin"
	}
	base, _, err := mime.ParseMediaType(mt)
	if err != nil {
		base = strings.ToLower(strings.TrimSpace(strings.SplitN(mt, ";", 2)[0]))
	}
	if e, ok := extTable[base]; ok {
		return e
	}
	if exts, _ := mime.ExtensionsByType(base); len(exts) > 0 {
		if e := exts[0]; validExt(e) {
			return e
		}
	}
	return ".bin"
}

func validExt(e string) bool {
	if len(e) < 2 || len(e) > 10 || e[0] != '.' {
		return false
	}
	for _, r := range e[1:] {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}
