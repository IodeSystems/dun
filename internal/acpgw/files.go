package acpgw

// The gateway's file API, dun-acp's own (not ACP), for the desk's editor:
// list, read, write and find files, and a WebSocket that watches open files
// (fshub.go). Every path is confined to a root: the working directory of a
// session the gateway holds. Design: docs/dun-acp.md "Editor".

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// maxFile bounds a file the editor opens or an agent reads or writes: its
// text rides one WebSocket message.
const maxFile = 8 << 20

// Find's bounds: a listing for fuzzy matching in the desk, not an index.
const (
	maxFind     = 50000
	maxFindDirs = 20000
)

// skipDirs are not listed by find: tools' caches, dependencies and build
// output, which drown a project's own files.
var skipDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true, ".jj": true, "node_modules": true, ".venv": true, "venv": true,
	"__pycache__": true, ".mypy_cache": true, ".pytest_cache": true, ".ruff_cache": true, ".cache": true,
	".next": true, ".turbo": true, ".gradle": true, ".idea": true, "target": true, ".direnv": true,
}

var (
	errOutside  = errors.New("outside the session roots")
	errNotText  = errors.New("not a text file")
	errTooLarge = fmt.Errorf("larger than %d MiB", maxFile>>20)
)

// version is a file's content hash: what a write must name to replace it.
func version(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:16])
}

// resolve is p with every symlink resolved. A path that does not exist
// yet resolves its longest existing prefix and keeps the rest, so a new
// file can be confined too; a dangling symlink on the way is refused, as
// writing through it would land wherever it points.
func resolve(p string) (string, error) {
	cur, rest := filepath.Clean(p), ""
	for {
		r, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(r, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if _, lerr := os.Lstat(cur); lerr == nil {
			return "", fmt.Errorf("%s: a dangling symlink", cur)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// within reports whether p is root or under it; both are resolved.
func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// confine resolves the absolute path p and returns it if it is inside one
// of roots (resolved too), else errOutside.
func confine(p string, roots []string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%q: the path must be absolute", p)
	}
	real, err := resolve(p)
	if err != nil {
		return "", err
	}
	for _, r := range roots {
		rr, err := filepath.EvalSymlinks(r)
		if err != nil {
			continue
		}
		if within(rr, real) {
			return real, nil
		}
	}
	return "", fmt.Errorf("%s: %w", p, errOutside)
}

// readText reads a confined path as text, with its version.
func readText(real string) (string, string, error) {
	f, err := os.Open(real)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		return "", "", fmt.Errorf("%s: a directory", real)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return "", "", err
	}
	if len(b) > maxFile {
		return "", "", errTooLarge
	}
	if !isText(b) {
		return "", "", errNotText
	}
	return string(b), version(b), nil
}

func isText(b []byte) bool {
	head := b
	if len(head) > 8000 {
		head = head[:8000]
	}
	return bytes.IndexByte(head, 0) < 0 && utf8.Valid(b)
}

// writeText replaces a confined path's content: a temporary file renamed
// over it, keeping its mode, so a reader never sees half a file and a
// symlink put there since it was confined is replaced, not followed.
// Missing parent directories are made.
func writeText(real, content string) (string, error) {
	if len(content) > maxFile {
		return "", errTooLarge
	}
	mode := fs.FileMode(0o644)
	if fi, err := os.Stat(real); err == nil {
		if fi.IsDir() {
			return "", fmt.Errorf("%s: a directory", real)
		}
		mode = fi.Mode().Perm()
	}
	dir := filepath.Dir(real)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(real)+".dun-acp-*")
	if err != nil {
		return "", err
	}
	_, werr := tmp.WriteString(content)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp.Name(), mode)
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), real)
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		return "", werr
	}
	return version([]byte(content)), nil
}

// roots is the working directories of the sessions every agent holds.
func (s *Server) roots() []string {
	seen := map[string]bool{}
	var out []string
	for _, a := range s.agentList() {
		for _, r := range a.roots() {
			if !seen[r] {
				seen[r] = true
				out = append(out, r)
			}
		}
	}
	sort.Strings(out)
	return out
}

// personRoots is where the person's own desk may read and write: anywhere
// the host user can, the OS's permissions the only limit (Carl 2026-12-15:
// "outside the session roots" error is quite annoying, can we override
// that?"). The desk opens a shell on the host as that user (term.go), so
// confining its file routes to the session roots kept nothing from the
// person, only made them type a cat. An agent's fs/* stays confined to its
// own session's folder (fsagent.go); roots() is still what the desk lists.
func (s *Server) personRoots() []string { return []string{"/"} }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fileError(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	switch {
	case errors.Is(err, errOutside):
		code = http.StatusForbidden
	case errors.Is(err, fs.ErrNotExist):
		code = http.StatusNotFound
	case errors.Is(err, errNotText):
		code = http.StatusUnsupportedMediaType
	case errors.Is(err, errTooLarge):
		code = http.StatusRequestEntityTooLarge
	}
	http.Error(w, err.Error(), code)
}

// serveFiles is the file API:
//
//	GET /fs/roots              the session roots
//	GET /fs/list?path=DIR      a directory's entries
//	GET /fs/dirs?path=DIR      a directory's folders, for picking where a
//	                           session starts: under the home or a root
//	GET /fs/file?path=FILE     {path, content, version}
//	PUT /fs/file?path=FILE     {content, version} → {version}; 409 with the
//	                           disk's {version, content} when version is
//	                           stale ("" creates a file that must not exist)
//	GET /fs/find?root=DIR      the files under a root, for fuzzy finding
//	GET /fs/image?path=FILE    an image's bytes, for a preview (images.go)
//	GET /fs/ws                 WebSocket: watch open files, answer for buffers
func (s *Server) serveFiles(w http.ResponseWriter, r *http.Request) {
	proto, ok := s.gate(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	switch strings.TrimPrefix(r.URL.Path, "/fs/") {
	case "roots":
		writeJSON(w, 200, map[string]any{"roots": append([]string{}, s.roots()...)})
	case "list":
		s.fsList(w, q.Get("path"))
	case "dirs":
		s.fsDirs(w, q.Get("path")) // sessions.go
	case "file":
		switch r.Method {
		case http.MethodGet:
			real, err := confine(q.Get("path"), s.personRoots())
			if err != nil {
				fileError(w, err)
				return
			}
			content, v, err := readText(real)
			if err != nil {
				fileError(w, err)
				return
			}
			writeJSON(w, 200, map[string]any{"path": q.Get("path"), "content": content, "version": v, "readOnly": !writable(real)})
		case http.MethodPut:
			s.fsWrite(w, r, q.Get("path"))
		default:
			w.Header().Set("Allow", "GET, PUT")
			http.Error(w, "GET or PUT", http.StatusMethodNotAllowed)
		}
	case "find":
		s.fsFind(w, q.Get("root"))
	case "image":
		s.fsImage(w, q.Get("path"))
	case "ws":
		s.hub.serve(w, r, proto)
	default:
		http.NotFound(w, r)
	}
}

type dirEntry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size,omitempty"`
	Link bool   `json:"link,omitempty"`
}

func (s *Server) fsList(w http.ResponseWriter, p string) {
	real, err := confine(p, s.personRoots())
	if err != nil {
		fileError(w, err)
		return
	}
	ents, err := os.ReadDir(real)
	if err != nil {
		fileError(w, err)
		return
	}
	out := make([]dirEntry, 0, len(ents))
	for _, e := range ents {
		d := dirEntry{Name: e.Name(), Dir: e.IsDir(), Link: e.Type()&fs.ModeSymlink != 0}
		if fi, err := os.Stat(filepath.Join(real, e.Name())); err == nil {
			d.Dir = fi.IsDir()
			if !d.Dir {
				d.Size = fi.Size()
			}
		}
		out = append(out, d)
	}
	writeJSON(w, 200, map[string]any{"path": p, "entries": out})
}

func (s *Server) fsWrite(w http.ResponseWriter, r *http.Request, p string) {
	real, err := confine(p, s.personRoots())
	if err != nil {
		fileError(w, err)
		return
	}
	var body struct {
		Content *string `json:"content"`
		Version *string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2*maxFile)).Decode(&body); err != nil || body.Content == nil || body.Version == nil {
		http.Error(w, `a write is {"content": ..., "version": ...}; version "" creates a new file`, http.StatusBadRequest)
		return
	}
	s.hub.writeMu.Lock()
	defer s.hub.writeMu.Unlock()
	cur, curV, err := readText(real)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fileError(w, err)
		return
	}
	if curV != *body.Version {
		res := map[string]any{"version": curV, "exists": exists}
		if exists {
			res["content"] = cur
		}
		writeJSON(w, http.StatusConflict, res)
		return
	}
	s.hub.expect(real, version([]byte(*body.Content)))
	v, err := writeText(real, *body.Content)
	if err != nil {
		fileError(w, err)
		return
	}
	s.hub.changed(real, *body.Content, v, changeBy{By: "desk"})
	writeJSON(w, 200, map[string]string{"version": v})
}

func (s *Server) fsFind(w http.ResponseWriter, root string) {
	real, err := confine(root, s.personRoots())
	if err != nil {
		fileError(w, err)
		return
	}
	files := []string{}
	dirs, truncated := 0, false
	errStop := errors.New("stop")
	_ = filepath.WalkDir(real, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if p != real && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			if dirs++; dirs > maxFindDirs {
				truncated = true
				return errStop
			}
			return nil
		}
		if len(files) >= maxFind {
			truncated = true
			return errStop
		}
		rel, _ := filepath.Rel(real, p)
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	writeJSON(w, 200, map[string]any{"root": root, "files": files, "truncated": truncated})
}

// writable is whether the host user may write the file at real (a file the
// editor opens read-only otherwise).
func writable(real string) bool {
	return unix.Access(real, unix.W_OK) == nil
}
