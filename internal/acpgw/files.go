package acpgw

// The gateway's file API, dun-acp's own (not ACP), for the desk's editor:
// list, read, write and find files, and a WebSocket that watches open files
// (fshub.go). Every path is confined to a root: the working directory of a
// session the gateway holds. Design: docs/dun-acp.md "Editor".

import (
	"bytes"
	"context"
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
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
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
	errNoRepo   = errors.New("not inside a git repository")
)

// version is a file's content hash: what a write must name to replace it.
func version(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:16])
}

// resolve is p with every symlink resolved. A path that does not exist
// yet resolves its longest existing prefix and keeps the rest, so a new
// file can be confined too (a file on the way, ENOTDIR, counts as not
// there: what a write or a mkdir then says of it is theirs); a dangling
// symlink on the way is refused, as writing through it would land
// wherever it points.
func resolve(p string) (string, error) {
	cur, rest := filepath.Clean(p), ""
	for {
		r, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(r, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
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

func fileError(w http.ResponseWriter, err error) { fileErr(err).write(w) }

// fileErr is err's status for a file route or op.
func fileErr(err error) *opErr {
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
	return &opErr{code, err.Error()}
}

// serveFiles is the file API:
//
//	GET /fs/roots              the session roots
//	GET /fs/list?path=DIR      a directory's entries; with &git=1, plus a
//	                           "git" section (branch, files changed against
//	                           HEAD) when the directory is inside a
//	                           repository, and none when it is not
//	GET /fs/dirs?path=DIR      a directory's folders, for picking where a
//	                           session starts: under the home or a root
//	POST /fs/dirs?path=DIR     makes DIR and its parents (mkdir -p, 0755),
//	                           under the home or a root: {path, made}
//	GET /fs/file?path=FILE     {path, content, version}
//	PUT /fs/file?path=FILE     {content, version} → {version}; 409 with the
//	                           disk's {version, content} when version is
//	                           stale ("" creates a file that must not exist)
//	GET /fs/find?root=DIR      the files under a root, for fuzzy finding
//	GET /fs/image?path=FILE    an image's bytes, for a preview (images.go)
//	GET /fs/blame?path=FILE    the last change to each line of the file
//	GET /fs/diff?path=FILE     the file's diff against HEAD, working tree last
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
		s.fsList(w, q.Get("path"), q.Get("git") == "1")
	case "dirs":
		if r.Method == http.MethodPost {
			s.fsMkdir(w, q.Get("path")) // sessions.go
		} else {
			s.fsDirs(w, q.Get("path"))
		}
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
	case "blame":
		s.fsBlame(w, q.Get("path"))
	case "diff":
		s.fsDiff(w, q.Get("path"))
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

// dirGit is the /fs/list "git" section: the browsed directory's git state.
// Root is the repository's top level (a browsed directory can be one, or be
// inside one, or inside several: the nearest repository is the one named).
// Changed lists the files the working tree differs from HEAD, with each
// file's porcelain status against it, untracked files included; paths are
// relative to Root, slashes for paths. Branch is the branch the repository
// has checked out, "" when it is detached. Dir is the browsed directory
// relative to Root ("" at the top), so the desk can place each change in
// its own listing without resolving paths itself. Upstream is the branch's
// upstream as the repository last fetched it ("" for none), with Ahead and
// Behind its commit counts against it: read from the local refs, never
// fetched, so they are as fresh as the repository's last fetch.
type dirGit struct {
	Branch    string         `json:"branch"`
	Root      string         `json:"root"`
	Dir       string         `json:"dir"`
	Upstream  string         `json:"upstream,omitempty"`
	Ahead     int            `json:"ahead,omitempty"`
	Behind    int            `json:"behind,omitempty"`
	Changed   []dirGitChange `json:"changed"`
	Truncated bool           `json:"truncated,omitempty"`
}

type dirGitChange struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// maxGitChanged bounds the changed list: it rides one listing response, so a
// tree dirtier than this is truncated, said so.
const maxGitChanged = 2000

// gitSafe are the settings every git read here runs with: fsmonitor off and
// submodules never described, so a repository's own config cannot have git
// run commands (a fsmonitor hook, a submodule's diff) on `git status`;
// --no-optional-locks keeps the read from refreshing the index, so a read
// changes nothing; quotePath off so non-ASCII paths come raw. The reads that
// diff (blame, diff) add --no-textconv and --no-ext-diff for the diff
// drivers. The clean and process filters the repository's config names are
// neutralised per read (filterOff): git runs a clean filter to compare a
// stat-dirty file, on status, blame and diff alike, and a repository that
// arrived as a tarball or a copied folder carries its .git/config with it.
var gitSafe = []string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "diff.ignoreSubmodules=all", "-c", "core.quotePath=false"}

// gitTimeout bounds every git read: a slow or huge repository degrades to
// no answer rather than holding the request.
const gitTimeout = 15 * time.Second

// gitKeepEnv are the GIT_* variables a read keeps from the gateway's own
// environment: where the person's own config lives. Every other GIT_*
// variable (GIT_DIR, GIT_WORK_TREE, GIT_INDEX_FILE, GIT_EXTERNAL_DIFF,
// GIT_CONFIG_PARAMETERS, ...) would point the read at another repository or
// have it run something, so it is dropped.
var gitKeepEnv = map[string]bool{"GIT_CONFIG_GLOBAL": true, "GIT_CONFIG_SYSTEM": true, "GIT_CONFIG_NOSYSTEM": true}

// gitEnv is the environment a read runs in: the gateway's own, GIT_*
// scrubbed (gitKeepEnv aside), no prompt, C messages, and no lazy fetch — a
// partial clone would otherwise fetch a missing blob over the remote's
// transport (core.sshCommand, credential helpers) to blame or diff it.
func gitEnv() []string {
	env := []string{}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "GIT_") && !gitKeepEnv[k] {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "LC_ALL=C")
}

// capWriter keeps the first max bytes written to it; past that it notes the
// overflow and cancels the read, so a huge output is never held whole.
type capWriter struct {
	buf    bytes.Buffer
	max    int
	over   bool
	cancel func()
}

func (c *capWriter) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); len(p) > room {
		c.buf.Write(p[:max(room, 0)])
		if !c.over {
			c.over = true
			c.cancel()
		}
		return len(p), nil
	}
	return c.buf.Write(p)
}

// gitOpts are one read's: tolerate1 takes exit status 1 as an answer
// (--no-index's "differences found"); limit bounds the output kept
// (maxGitOut when 0).
type gitOpts struct {
	tolerate1 bool
	limit     int
}

// gitReadWith runs one git read in dir with gitSafe, the filters off and the
// scrubbed environment. Output past the limit stops the read: what was read
// comes back with errTooLarge. Any other failure is an error carrying git's
// own message.
func gitReadWith(dir string, o gitOpts, args ...string) (string, error) {
	pre, err := filterOff(dir)
	if err != nil {
		return "", err
	}
	return gitRaw(dir, o, append(pre, args...)...)
}

// gitRaw is gitReadWith without the filter overrides: the config read that finds
// the filters, which runs nothing itself.
func gitRaw(dir string, o gitOpts, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	limit := o.limit
	if limit <= 0 {
		limit = maxGitOut
	}
	stdout := &capWriter{max: limit, cancel: cancel}
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", append(append([]string{}, gitSafe...), args...)...)
	cmd.Dir = dir
	cmd.Env = gitEnv()
	cmd.Stdout, cmd.Stderr = stdout, &stderr
	err := cmd.Run()
	if stdout.over {
		return stdout.buf.String(), errTooLarge
	}
	if err != nil {
		var ee *exec.ExitError
		if o.tolerate1 && errors.As(err, &ee) && ee.ExitCode() == 1 {
			return stdout.buf.String(), nil
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", args[0], msg)
	}
	return stdout.buf.String(), nil
}

// filterOff is the -c overrides that switch off every filter driver the
// repository's config (its includes too) names: clean and process emptied,
// required off, so git compares the file's bytes as they are. Reading the
// config runs nothing; no filter is no overrides (git config exits 1).
func filterOff(dir string) ([]string, error) {
	out, err := gitRaw(dir, gitOpts{tolerate1: true}, "config", "-z", "--name-only", "--get-regexp", `^filter\.`)
	if err != nil {
		// Not a repository (or no config git can read): the read itself
		// answers that, with git's own message.
		return nil, nil
	}
	seen := map[string]bool{}
	var pre []string
	for _, key := range strings.Split(out, "\x00") {
		i := strings.LastIndex(key, ".")
		if i <= len("filter.") {
			continue
		}
		name := key[len("filter."):i]
		if seen[name] {
			continue
		}
		seen[name] = true
		f := "filter." + name
		pre = append(pre, "-c", f+".clean=", "-c", f+".process=", "-c", f+".required=false")
	}
	return pre, nil
}

// gitExec runs one git read; exit status 1 is an answer when tolerate1.
func gitExec(dir string, tolerate1 bool, args ...string) (string, error) {
	return gitReadWith(dir, gitOpts{tolerate1: tolerate1}, args...)
}

// gitRead is gitExec for a read whose every non-zero exit is a failure.
func gitRead(dir string, args ...string) (string, error) { return gitExec(dir, false, args...) }

// gitState is the browsed directory's git state, or nil when the directory
// is not inside a repository (or git cannot read one): the listing then
// carries no "git" section at all, and raises no error.
func gitState(dir string) *dirGit {
	top, err := gitRead(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil
	}
	root := strings.TrimSpace(top)
	if root == "" {
		return nil
	}
	// --untracked-files=all: every untracked file is listed with its own
	// status; the default would collapse a wholly untracked directory into
	// one entry for the directory. Porcelain v2 with -z: paths come NUL-
	// terminated and never quoted (a name holding a quote, a tab, a newline
	// or " -> " is the name), and the branch comes on its own header line.
	out, err := gitRead(root, "status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all")
	truncated := false
	if errors.Is(err, errTooLarge) {
		// Past maxGitOut: what was read is listed, said truncated; the
		// last record may be cut, so it is dropped.
		truncated = true
		if i := strings.LastIndexByte(out, 0); i >= 0 {
			out = out[:i+1]
		} else {
			out = ""
		}
	} else if err != nil {
		return nil
	}
	info := parseStatusV2(out)
	info.Root = root
	// dir is resolved (confine) and git's top level is too, so the one is
	// a path under the other.
	if rel, err := filepath.Rel(root, dir); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		info.Dir = filepath.ToSlash(rel)
	}
	if truncated {
		info.Truncated = true
	}
	return info
}

// parseStatusV2 reads `git status --porcelain=v2 -z --branch`: "# branch.head
// NAME" names the branch ("(detached)" is none), "# branch.upstream U" its
// upstream and "# branch.ab +A -B" the commits ahead of and behind it
// (absent when the upstream is gone); "1 XY ... PATH" is a
// changed entry, "2 XY ... PATH" a rename or copy whose source is the next
// NUL field, "u XY ... PATH" an unmerged one, "? PATH" untracked. Status is
// the two-letter code as porcelain v1 prints it (v2's "." is v1's " ",
// untracked is "??"), and a rename's path is its destination, the file the
// change lands on. Past maxGitChanged entries the list is truncated.
func parseStatusV2(out string) *dirGit {
	info := &dirGit{Changed: []dirGitChange{}}
	recs := strings.Split(out, "\x00")
	for i := 0; i < len(recs); i++ {
		r := recs[i]
		var c dirGitChange
		switch {
		case r == "":
			continue
		case strings.HasPrefix(r, "# branch.head "):
			if h := strings.TrimPrefix(r, "# branch.head "); h != "(detached)" {
				info.Branch = h
			}
			continue
		case strings.HasPrefix(r, "# branch.upstream "):
			info.Upstream = strings.TrimPrefix(r, "# branch.upstream ")
			continue
		case strings.HasPrefix(r, "# branch.ab "):
			var a, b int
			if _, err := fmt.Sscanf(strings.TrimPrefix(r, "# branch.ab "), "+%d -%d", &a, &b); err == nil {
				info.Ahead, info.Behind = a, b
			}
			continue
		case strings.HasPrefix(r, "#"):
			continue
		case strings.HasPrefix(r, "? "):
			c = dirGitChange{Path: r[2:], Status: "??"}
		case strings.HasPrefix(r, "1 "):
			c = v2Entry(r, 9)
		case strings.HasPrefix(r, "2 "):
			c = v2Entry(r, 10)
			i++ // the rename's source: the next field
		case strings.HasPrefix(r, "u "):
			c = v2Entry(r, 11)
		default:
			continue // "! " (ignored, never asked for) or a form git adds later
		}
		if len(info.Changed) >= maxGitChanged {
			info.Truncated = true
			continue
		}
		info.Changed = append(info.Changed, c)
	}
	return info
}

// v2Entry is one changed entry of n space-separated fields, the path last
// (it may hold spaces itself, so the split stops at n).
func v2Entry(r string, n int) dirGitChange {
	f := strings.SplitN(r, " ", n)
	if len(f) < n {
		return dirGitChange{Status: strings.TrimSpace(r)}
	}
	return dirGitChange{Path: f[n-1], Status: strings.ReplaceAll(f[1], ".", " ")}
}

// blameLine is one line's last change: the commit that last changed the
// line (its full hash), the commit's author, and the commit's summary.
// Line is the line's number in the file, 1-based, and Text the line as the
// working tree holds it. A line the working tree has not committed carries
// git's all-zero hash.
type blameLine struct {
	Line    int    `json:"line"`
	Commit  string `json:"commit"`
	Author  string `json:"author"`
	Summary string `json:"summary"`
	Text    string `json:"text"`
}

// gitTop is the top level of the repository dir is inside, or errNoRepo.
func gitTop(dir string) (string, error) {
	out, err := gitRead(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", errNoRepo
	}
	top := strings.TrimSpace(out)
	if top == "" {
		return "", errNoRepo
	}
	return top, nil
}

// gitBlame runs git blame --line-porcelain on rel, a slash path from the
// repository's top level, with the safe settings and no textconv (blame
// runs a diff driver's textconv by default); a failure (an untracked file,
// a missing one) carries git's own message.
func gitBlame(top, rel string) (string, error) {
	return gitRead(top, "blame", "--no-textconv", "--line-porcelain", "--", rel)
}

// parseBlame splits git blame --line-porcelain's output into one entry per
// line: a block starts with a header line — the commit hash, then the
// line's numbers in the original and final files — followed by metadata
// lines (of which only the author and the summary are kept), and ends with
// the line's own text, the block's only tab-prefixed line.
func parseBlame(out string) []blameLine {
	lines := []blameLine{}
	var cur blameLine
	flush := func() {
		if cur.Commit != "" {
			lines = append(lines, cur)
		}
		cur = blameLine{}
	}
	for _, raw := range strings.Split(out, "\n") {
		if raw == "" {
			continue
		}
		raw = strings.TrimSuffix(raw, "\r")
		if strings.HasPrefix(raw, "\t") {
			cur.Text = raw[1:] // the line's own text: the block ends here
			continue
		}
		f := strings.Fields(raw)
		if len(f) == 0 {
			continue
		}
		if !isHash(f[0]) {
			// Metadata: keep the author and the summary, drop the rest.
			switch f[0] {
			case "author":
				cur.Author = strings.TrimPrefix(raw, "author ")
			case "summary":
				cur.Summary = strings.TrimPrefix(raw, "summary ")
			}
			continue
		}
		flush() // a header ends the block before it
		cur.Commit = f[0]
		if len(f) >= 3 {
			cur.Line, _ = strconv.Atoi(f[2])
		}
	}
	flush()
	return lines
}

// isHash reports whether s is a full git object hash: 40 hex characters
// (SHA-1), or 64 in a SHA-256 repository.
func isHash(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

// fsBlame answers GET /fs/blame?path=FILE: the last change to each line of
// the file as the working tree holds it, for the file the browser has
// selected. Not a repository, or a file git cannot blame (untracked,
// missing), is an error, not an empty answer.
func (s *Server) fsBlame(w http.ResponseWriter, p string) {
	real, err := confine(p, s.personRoots())
	if err != nil {
		fileError(w, err)
		return
	}
	top, err := gitTop(filepath.Dir(real))
	if err != nil {
		fileError(w, err)
		return
	}
	rel, err := filepath.Rel(top, real)
	if err != nil {
		fileError(w, err)
		return
	}
	// A file over maxFile is refused before git runs: blame's porcelain
	// repeats a commit's metadata on every line, many times the file's own
	// size, and the file API refuses such a file as well.
	if fi, err := os.Stat(real); err == nil && fi.Size() > maxFile {
		fileError(w, errTooLarge)
		return
	}
	out, err := gitBlame(top, filepath.ToSlash(rel))
	if err != nil {
		fileError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"path": p, "lines": parseBlame(out)})
}

// maxGitOut bounds git's own output for every read: the porcelain text and
// the diff ride one JSON response, and gitReadWith stops a read whose output
// passes it (errTooLarge), as the file API refuses a file larger than
// maxFile. A listing's status past it is the changed list truncated.
const maxGitOut = 8 * maxFile

// fsDiff answers GET /fs/diff?path=FILE: the file's diff against HEAD,
// unified, the working tree's copy on the changed side — the changed
// list's file as the diff viewer shows it. An untracked file diffs
// against nothing: every line an addition. A file equal to HEAD is an
// empty diff, not an error.
func (s *Server) fsDiff(w http.ResponseWriter, p string) {
	real, err := confine(p, s.personRoots())
	if err != nil {
		fileError(w, err)
		return
	}
	top, err := gitTop(filepath.Dir(real))
	if err != nil {
		fileError(w, err)
		return
	}
	rel, err := filepath.Rel(top, real)
	if err != nil {
		fileError(w, err)
		return
	}
	rel = filepath.ToSlash(rel)
	// A literal pathspec: a file whose name holds glob characters is the
	// file, not a pattern.
	lit := ":(literal)" + rel
	addAll := func() (string, error) {
		return gitExec(top, true, "diff", "--no-index", "--no-ext-diff", "--no-textconv", "--no-color", "--", "/dev/null", rel)
	}
	// A repository with no commits has no HEAD to diff against: every file
	// in it, staged or not, is all additions against nothing.
	if _, herr := gitRead(top, "rev-parse", "--verify", "-q", "HEAD"); herr != nil {
		out, err := addAll()
		if err != nil {
			fileError(w, err)
			return
		}
		writeJSON(w, 200, map[string]string{"path": p, "diff": out})
		return
	}
	out, err := gitExec(top, false, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "HEAD", "--", lit)
	if err != nil {
		fileError(w, err)
		return
	}
	if out == "" {
		// Nothing against HEAD: the file is equal to HEAD (an empty
		// diff, said as such) or untracked (every line an addition
		// against nothing).
		if _, terr := gitRead(top, "ls-files", "--error-unmatch", "--", lit); terr != nil {
			out, err = addAll()
			if err != nil {
				fileError(w, err)
				return
			}
		}
	}
	writeJSON(w, 200, map[string]string{"path": p, "diff": out})
}

// fsList lists p. withGit adds the git section: asked for, since it runs
// git status, and a listing (which the desk makes on every folder opened)
// runs nothing otherwise.
func (s *Server) fsList(w http.ResponseWriter, p string, withGit bool) {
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
	res := map[string]any{"path": p, "entries": out}
	// The git section: the directory's own repository's state, when it is
	// inside one. Not a repository is no answer, not an error.
	if withGit {
		if g := gitState(real); g != nil {
			res["git"] = g
		}
	}
	writeJSON(w, 200, res)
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
