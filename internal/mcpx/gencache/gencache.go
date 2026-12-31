// Package gencache keeps the generated mcpx bindings on disk and links them
// into a session's library directory.
//
// Cache layout: <root>/<lang>/<key>/<module files>, where key is
// "<tools-hash>@<generator>@<server-id hash>" (the hash with ':' and other
// path-unsafe bytes replaced; the first 16 hex digits of the server id's
// SHA-256). A key dir holds one server's module, named by its module name. A new generator
// version is a new key, so it invalidates by construction. Each module is
// finished by a "<module>.ok" marker (JSON: file list) written last, so a
// reader that finds the marker finds every file. Writes are tmp file +
// rename (identical content, so two sessions generating the same key race
// harmlessly: the last rename wins). Files are 0600, dirs 0700. A session's
// Invalidate or Prune can remove a module another session is linking: Link
// then generates it again rather than fail.
//
// Link copies instead of symlinking: a copy stays valid when the cache
// prunes, and a symlink into $DUN_HOME would dangle or be refused under a
// read-only Docker mount of only the session lib dir.
package gencache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/mcpx/gen/python"
	"github.com/iodesystems/dun/internal/mcpx/gen/ts"
	"github.com/iodesystems/dun/internal/mcpx/schema"
)

// Generator is the default generator version recorded in headers and keys.
// Bump it when an emitter's output changes.
const Generator = "mcpx-gen/1"

// DefaultKeep is how many tools hashes per server+lang Prune keeps.
const DefaultKeep = 5

const (
	Python = "python"
	TS     = "ts"
)

// Cache is a generated-bindings cache rooted at Root ($DUN_HOME/mcp/gen).
type Cache struct {
	Root string
	// Generator overrides the default generator version (tests).
	Generator string
	// Keep is the number of hashes per server+lang Prune keeps (0: DefaultKeep).
	Keep int
}

// Binding is the mcp.bindings result minus the server and tools hash echo.
type Binding struct {
	Server    string
	Lang      string
	ToolsHash string
	// Path is the module file (python: <server>.py; ts: <server>.js) in the cache.
	Path string
	// Import is what a program writes.
	Import    string
	Generator string
	// Files are the absolute paths of every file of the module.
	Files []string
}

type marker struct {
	Files []string `json:"files"`
}

func (c *Cache) gen() string {
	if c.Generator != "" {
		return c.Generator
	}
	return Generator
}

var unsafeRe = regexp.MustCompile(`[^A-Za-z0-9._+-]`)

// key is the key dir of server's module for toolsHash. The server id is in
// it (a hash of it: "a-b" and "a_b" have one module name, and a module
// names its server), so two servers never share a module.
func (c *Cache) key(server, toolsHash string) string {
	id := sha256.Sum256([]byte(server))
	return unsafeRe.ReplaceAllString(toolsHash, "_") + "@" + unsafeRe.ReplaceAllString(c.gen(), "_") + "@" + hex.EncodeToString(id[:8])
}

func checkLang(lang string) error {
	if lang != Python && lang != TS {
		return fmt.Errorf("gencache: unknown lang %q", lang)
	}
	return nil
}

// moduleName is the file base: python's identifier, ts's file base.
func moduleName(lang, server string) string {
	if lang == Python {
		return python.ModuleName(server)
	}
	b := regexp.MustCompile(`[^A-Za-z0-9._-]`).ReplaceAllString(server, "_")
	b = strings.TrimLeft(b, ".")
	if len(b) > 80 {
		b = b[:80]
	}
	if b == "" {
		return "server"
	}
	return b
}

func importPath(lang, mod string) string {
	if lang == Python {
		return "dun_mcp.servers." + mod
	}
	return "@iodesystems/dun-mcp/servers/" + mod + ".js"
}

// Get returns the binding for server's docs, generating it on a miss.
func (c *Cache) Get(server, lang string, docs []*schema.Doc) (*Binding, error) {
	b, _, err := c.get(server, lang, docs, false)
	return b, err
}

// get is Get; with read, it answers each module file's content too
// (by base name). A hit's file another cache user removes before it is
// read (Invalidate, Prune: another session's server changed) is a miss:
// the module is generated again, and its content answered from memory.
func (c *Cache) get(server, lang string, docs []*schema.Doc, read bool) (*Binding, map[string][]byte, error) {
	if err := checkLang(lang); err != nil {
		return nil, nil, err
	}
	hash := schema.ToolsHash(docs)
	dir := filepath.Join(c.Root, lang, c.key(server, hash))
	mod := moduleName(lang, server)
	b := &Binding{Server: server, Lang: lang, ToolsHash: hash, Import: importPath(lang, mod), Generator: c.gen()}

	okPath := filepath.Join(dir, mod+".ok")
	if names, ok := readMarker(okPath, dir); ok {
		data, ok := map[string][]byte{}, true
		for i := 0; read && ok && i < len(names); i++ {
			raw, err := os.ReadFile(filepath.Join(dir, names[i]))
			data[names[i]], ok = raw, err == nil
		}
		if ok {
			now := nowFn()
			_ = os.Chtimes(okPath, now, now) // recency for Prune
			return fill(b, dir, names, lang), data, nil
		}
	}

	var files []ts.File
	if lang == Python {
		files = []ts.File{{Name: mod + ".py", Content: python.Emit(server, docs, c.gen())}}
	} else {
		files = ts.Emit(server, docs, c.gen())
	}
	var names []string // atomicWrite makes dir
	data := map[string][]byte{}
	// .d.ts first so a .js is never visible without its types.
	sort.SliceStable(files, func(i, j int) bool {
		return strings.HasSuffix(files[i].Name, ".d.ts") && !strings.HasSuffix(files[j].Name, ".d.ts")
	})
	var werr error
	for _, f := range files {
		if err := atomicWrite(filepath.Join(dir, f.Name), f.Content); err != nil && werr == nil {
			werr = err
		}
		names = append(names, f.Name)
		data[f.Name] = f.Content
	}
	if werr == nil {
		mk, _ := json.Marshal(marker{Files: names})
		werr = atomicWrite(okPath, mk)
	}
	// With read, the content answers from memory: a module another
	// session removes as it is written (its key dir gone between the
	// mkdir and the write) is not cached this time, and the caller still
	// links it. Without, the caller needs the cached file.
	if werr != nil && !read {
		return nil, nil, werr
	}
	return fill(b, dir, names, lang), data, nil
}

func fill(b *Binding, dir string, names []string, lang string) *Binding {
	for _, n := range names {
		p := filepath.Join(dir, n)
		b.Files = append(b.Files, p)
		if (lang == Python && strings.HasSuffix(n, ".py")) || (lang == TS && strings.HasSuffix(n, ".js")) {
			b.Path = p
		}
	}
	return b
}

func readMarker(okPath, dir string) ([]string, bool) {
	raw, err := os.ReadFile(okPath)
	if err != nil {
		return nil, false
	}
	var m marker
	if json.Unmarshal(raw, &m) != nil || len(m.Files) == 0 {
		return nil, false
	}
	for _, n := range m.Files {
		if n != filepath.Base(n) {
			return nil, false
		}
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			return nil, false
		}
	}
	return m.Files, true
}

// atomicWrite writes data to path via a tmp file in the same dir and a rename.
func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-*")
	for try := 0; errors.Is(err, fs.ErrNotExist) && try < 5; try++ {
		// No dir, or removeModule removed it (empty) since it was made:
		// made again. The tmp file in it then keeps it from removal.
		// MkdirAll's own error is that race too ("file exists" for a dir
		// removed between its mkdir and its stat): the next try says.
		_ = os.MkdirAll(dir, 0o700)
		f, err = os.CreateTemp(dir, ".tmp-*")
	}
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(0o600)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// Entry is one server a session may use: docs are already filtered to the
// tools the session allows.
type Entry struct {
	Server string
	Docs   []*schema.Doc
}

// Link makes each entry's module importable under sessionLibDir and removes
// module files of servers no longer in entries. Python: <lib>/python/dun_mcp/servers/<ident>.py;
// ts: <lib>/node/@iodesystems/dun-mcp/servers/<server>.js and .d.ts. Two
// servers with one module name is an error. The runtime package itself is
// not written here.
func (c *Cache) Link(sessionLibDir, lang string, entries []Entry) ([]*Binding, error) {
	if err := checkLang(lang); err != nil {
		return nil, err
	}
	var dir string
	if lang == Python {
		dir = filepath.Join(sessionLibDir, "python", "dun_mcp", "servers")
	} else {
		dir = filepath.Join(sessionLibDir, "node", "@iodesystems", "dun-mcp", "servers")
	}
	seen := map[string]string{}
	for _, e := range entries {
		m := moduleName(lang, e.Server)
		if o, dup := seen[m]; dup {
			return nil, fmt.Errorf("gencache: servers %q and %q both map to module %q", o, e.Server, m)
		}
		seen[m] = e.Server
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	want := map[string]bool{}
	if lang == Python {
		want["__init__.py"] = true
		if err := atomicWrite(filepath.Join(dir, "__init__.py"), []byte("# generated by dun\n")); err != nil {
			return nil, err
		}
	}
	var out []*Binding
	for _, e := range entries {
		b, data, err := c.get(e.Server, lang, e.Docs, true)
		if err != nil {
			return nil, err
		}
		for _, f := range b.Files {
			n := filepath.Base(f)
			if err := atomicWrite(filepath.Join(dir, n), data[n]); err != nil {
				return nil, err
			}
			want[n] = true
		}
		out = append(out, b)
	}
	des, _ := os.ReadDir(dir)
	for _, de := range des {
		if !want[de.Name()] && !de.IsDir() {
			os.Remove(filepath.Join(dir, de.Name()))
		}
	}
	return out, nil
}

// Invalidate drops every cached module of server (list_changed, restart).
// Linked copies in session dirs are unaffected.
func (c *Cache) Invalidate(server string) error {
	var firstErr error
	for _, lang := range []string{Python, TS} {
		mod := moduleName(lang, server)
		for _, d := range keyDirs(filepath.Join(c.Root, lang)) {
			if err := removeModule(d, mod); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// Ref names one cached module: a session still links it.
type Ref struct {
	Server, Lang, ToolsHash string
}

// Prune keeps the newest Keep hashes (by last use) per server+lang, plus any
// in keep, and removes the rest. Safe to call at any time; a missing root is
// not an error.
func (c *Cache) Prune(keep []Ref) error {
	n := c.Keep
	if n <= 0 {
		n = DefaultKeep
	}
	pinned := map[string]bool{}
	for _, r := range keep {
		if checkLang(r.Lang) == nil {
			pinned[r.Lang+"\x00"+moduleName(r.Lang, r.Server)+"\x00"+c.key(r.Server, r.ToolsHash)] = true
		}
	}
	var firstErr error
	for _, lang := range []string{Python, TS} {
		type ent struct {
			dir string
			t   int64
		}
		byMod := map[string][]ent{}
		for _, d := range keyDirs(filepath.Join(c.Root, lang)) {
			des, _ := os.ReadDir(d)
			for _, de := range des {
				if !strings.HasSuffix(de.Name(), ".ok") {
					continue
				}
				fi, err := de.Info()
				if err != nil {
					continue
				}
				m := strings.TrimSuffix(de.Name(), ".ok")
				byMod[m] = append(byMod[m], ent{d, fi.ModTime().UnixNano()})
			}
		}
		for m, es := range byMod {
			sort.Slice(es, func(i, j int) bool { return es[i].t > es[j].t })
			kept := 0
			for _, e := range es {
				if pinned[lang+"\x00"+m+"\x00"+filepath.Base(e.dir)] {
					continue
				}
				if kept < n {
					kept++
					continue
				}
				if err := removeModule(e.dir, m); err != nil && firstErr == nil {
					firstErr = err
				}
			}
		}
	}
	return firstErr
}

var (
	pruneMu   sync.Mutex
	lastPrune = map[string]time.Time{}
)

// PruneAtMost is Prune(keep) unless a PruneAtMost of this Root ran within
// every (the bindings path of a busy socket calls it per request).
func (c *Cache) PruneAtMost(every time.Duration, keep []Ref) error {
	pruneMu.Lock()
	now := nowFn()
	if t, ok := lastPrune[c.Root]; ok && now.Sub(t) < every {
		pruneMu.Unlock()
		return nil
	}
	lastPrune[c.Root] = now
	pruneMu.Unlock()
	return c.Prune(keep)
}

func keyDirs(langDir string) []string {
	des, err := os.ReadDir(langDir)
	if err != nil {
		return nil
	}
	var out []string
	for _, de := range des {
		if de.IsDir() {
			out = append(out, filepath.Join(langDir, de.Name()))
		}
	}
	return out
}

// removeModule deletes mod's files (marker first, so readers miss it) and the
// key dir when nothing is left.
func removeModule(dir, mod string) error {
	okPath := filepath.Join(dir, mod+".ok")
	names, _ := readMarker(okPath, dir)
	if err := os.Remove(okPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, n := range names {
		os.Remove(filepath.Join(dir, n))
	}
	if des, _ := os.ReadDir(dir); len(des) == 0 {
		os.Remove(dir)
	}
	return nil
}

var nowFn = func() time.Time { return time.Now() }
