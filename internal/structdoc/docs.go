package structdoc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Validator sees an edit's file before and after and says what is wrong
// with it; any problem refuses the edit. path is the file's real path.
type Validator interface {
	Validate(path string, old, new []byte) []Problem
}

// ValidatorFunc is a func as a Validator.
type ValidatorFunc func(path string, old, new []byte) []Problem

// Validate calls f.
func (f ValidatorFunc) Validate(path string, old, new []byte) []Problem { return f(path, old, new) }

type registered struct {
	match func(path string) bool
	v     Validator
}

// Docs is the documents under a root: every path is confined to it, after
// symlinks, but for the files Allow names.
type Docs struct {
	root    string
	aliases map[string]string // a name (as "$DUN_PLAN") for a file outside the root
	allowed map[string]bool   // real paths outside the root that may be used

	mu         sync.Mutex
	validators []registered
	locks      map[string]*sync.Mutex
	// after, when set, runs after an edit's file is written, with the
	// file's real path and its bytes before and after. Its error is
	// named in the edit's answer: the write has happened by then.
	after func(path string, old, new []byte) error
}

// AfterWrite sets f, called after every edit that wrote a file, with the
// file's real path and its bytes before and after; an error f returns is
// named in the answer ("the file is written, but ..."), the write having
// already happened. A host's seam for what follows a write: plansvc.MountDocs
// registers the plan store's merge there, so every host that mounts gets it
// from one call. structdoc knows no host, so f comes from outside.
func (d *Docs) AfterWrite(f func(path string, old, new []byte) error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.after = f
}

func (d *Docs) afterWrite() func(path string, old, new []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.after
}

// New is the documents under root.
func New(root string) (*Docs, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("root: %w", err)
	}
	return &Docs{root: real, aliases: map[string]string{}, allowed: map[string]bool{}, locks: map[string]*sync.Mutex{}}, nil
}

// Root is the root, its symlinks resolved.
func (d *Docs) Root() string { return d.root }

// Allow lets file be used though it is outside the root, by its path or by
// name ("" none), e.g. "$DUN_PLAN". It is the real path, or an error.
func (d *Docs) Allow(name, file string) (string, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.allowed[real] = true
	if name != "" {
		d.aliases[name] = real
	}
	return real, nil
}

// Register adds v for the files match says yes to (a real path).
func (d *Docs) Register(match func(path string) bool, v Validator) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.validators = append(d.validators, registered{match, v})
}

// ErrOutside is a path outside the root.
var ErrOutside = errors.New("outside the root")

// Path is file's real path, refused when it is outside the root.
func (d *Docs) Path(file string) (string, error) {
	if file == "" {
		return "", errors.New("no file: an address is <file>#<path>")
	}
	d.mu.Lock()
	alias, ok := d.aliases[file]
	d.mu.Unlock()
	if ok {
		return alias, nil
	}
	p := file
	if !filepath.IsAbs(p) {
		p = filepath.Join(d.root, p)
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(p))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if !within(d.root, filepath.Clean(p)) {
				return "", fmt.Errorf("%s: %w (%s)", file, ErrOutside, d.root)
			}
			return "", fmt.Errorf("%s: no such file", file)
		}
		return "", err
	}
	d.mu.Lock()
	allowed := d.allowed[real]
	d.mu.Unlock()
	if !allowed && !within(d.root, real) {
		return "", fmt.Errorf("%s: %w (%s)", file, ErrOutside, d.root)
	}
	return real, nil
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// load reads and parses file.
func (d *Docs) load(file string) (string, *Doc, error) {
	real, err := d.Path(file)
	if err != nil {
		return "", nil, err
	}
	src, err := os.ReadFile(real)
	if err != nil {
		return "", nil, err
	}
	format := FormatOf(real)
	if format == "" {
		format = FormatOf(file)
	}
	if format == "" {
		return "", nil, fmt.Errorf("%s is not a structured document: Markdown (.md), JSON (.json), YAML (.yaml, .yml) or TOML (.toml)", file)
	}
	doc, err := ParseAs(format, file, src)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", file, err)
	}
	return real, doc, nil
}

// Outline is the outline of address (a file, or a node in it) to depth
// levels below it (0: all).
func (d *Docs) Outline(address string, depth int) (string, error) {
	file, path := SplitAddress(address)
	_, doc, err := d.load(file)
	if err != nil {
		return "", err
	}
	n, err := doc.Resolve(path)
	if err != nil {
		return "", err
	}
	return doc.Outline(n, depth), nil
}

// Read is the node at address, whole.
func (d *Docs) Read(address string) (string, error) {
	file, path := SplitAddress(address)
	_, doc, err := d.load(file)
	if err != nil {
		return "", err
	}
	n, err := doc.Resolve(path)
	if err != nil {
		return "", err
	}
	if n.NoRange != "" {
		return "", fmt.Errorf("%s has no text of its own: %s\n%s", where(n), n.NoRange, doc.Outline(n, 1))
	}
	return fmt.Sprintf("%s  %s  %s  base %s\n%s", Address(file, n), n.Kind, lines(n), doc.Hash, doc.Src[n.Start:n.End]), nil
}

// Address is n's address in file.
func Address(file string, n *Node) string {
	if p := PathOf(n); p != "" {
		return file + "#" + p
	}
	return file
}

// EditArgs is one doc_edit.
type EditArgs struct {
	Address string
	Edit
	// Base is the hash an outline or read gave; a file that has changed
	// since is refused ("" skips the check against it).
	Base string
}

// ErrChanged is an edit refused because the file changed.
var ErrChanged = errors.New("the file changed")

// Edit makes e: parsed again and validated before it is written, and
// written atomically, only when the file is still as it was read (and as
// e.Base says). What it did, and the new base.
func (d *Docs) Edit(e EditArgs) (string, error) {
	file, path := SplitAddress(e.Address)
	real, err := d.Path(file)
	if err != nil {
		return "", err
	}
	l := d.lock(real)
	l.Lock()
	defer l.Unlock()
	real, doc, err := d.load(file)
	if err != nil {
		return "", err
	}
	if e.Base != "" && e.Base != doc.Hash {
		return "", fmt.Errorf("%w since base %s: it is %s now. Edit again from this outline:\n%s", ErrChanged, e.Base, doc.Hash, doc.Outline(doc.Root, 2))
	}
	n, err := doc.Resolve(path)
	if err != nil {
		return "", err
	}
	out, err := doc.Apply(n, e.Edit)
	if err != nil {
		return "", err
	}
	next, err := ParseAs(doc.Format, file, out)
	if err != nil {
		var pe *ParseError
		if errors.As(err, &pe) {
			return "", fmt.Errorf("refused: the edit leaves %s %s (the edited text's line %d is %s). The file is unchanged",
				file, err, pe.Line, around(out, pe.Line))
		}
		return "", fmt.Errorf("refused: %v. The file is unchanged", err)
	}
	if len(next.Problems) > len(doc.Problems) {
		return "", fmt.Errorf("refused: the edit leaves %s with %s. The file is unchanged", file, problemList(next.Problems))
	}
	if probs := d.validate(real, doc.Src, out); len(probs) > 0 {
		return "", fmt.Errorf("refused by %s's validator: %s. The file is unchanged", file, problemList(probs))
	}
	if err := writeAtomic(real, doc.Src, out); err != nil {
		if errors.Is(err, ErrChanged) {
			if _, now, lerr := d.load(file); lerr == nil {
				return "", fmt.Errorf("%w while the edit was made: it is %s now. Edit again from this outline:\n%s", ErrChanged, now.Hash, now.Outline(now.Root, 2))
			}
		}
		return "", err
	}
	from, to := changed(doc.Src, out, next.lines)
	what := "edited"
	if e.Op == OpDelete {
		what = "deleted"
	}
	at := fmt.Sprintf("now lines %d-%d", from, to)
	if from > to {
		at = fmt.Sprintf("at line %d", from)
	}
	res := fmt.Sprintf("%s %s: %s; base %s", what, Address(file, n), at, next.Hash)
	if f := d.afterWrite(); f != nil {
		if err := f(real, doc.Src, out); err != nil {
			res += "; the file is written, but " + err.Error()
		}
	}
	return res, nil
}

func (d *Docs) lock(real string) *sync.Mutex {
	d.mu.Lock()
	defer d.mu.Unlock()
	l := d.locks[real]
	if l == nil {
		l = &sync.Mutex{}
		d.locks[real] = l
	}
	return l
}

func (d *Docs) validate(real string, old, new []byte) []Problem {
	d.mu.Lock()
	vs := append([]registered(nil), d.validators...)
	d.mu.Unlock()
	var probs []Problem
	for _, r := range vs {
		if r.match(real) {
			probs = append(probs, r.v.Validate(real, old, new)...)
		}
	}
	return probs
}

func problemList(ps []Problem) string {
	var s []string
	for _, p := range ps {
		s = append(s, p.String())
	}
	return strings.Join(s, "; ")
}

// around is line l of src, quoted, for an error.
func around(src []byte, l int) string {
	li := newLineIndex(src)
	if l < 1 || l > len(li) {
		return "at the end"
	}
	s := li[l-1]
	return fmt.Sprintf("%q", oneLine(string(src[s:lineEnd(src, s)]), 80))
}

// changed is the lines of new that differ from old (from > to: only taken out).
func changed(old, new []byte, li lineIndex) (int, int) {
	p := 0
	for p < len(old) && p < len(new) && old[p] == new[p] {
		p++
	}
	s := 0
	for s < len(old)-p && s < len(new)-p && old[len(old)-1-s] == new[len(new)-1-s] {
		s++
	}
	end := len(new) - s
	from := li.line(p)
	if end <= p {
		return from, from - 1
	}
	return from, li.line(end - 1)
}

// writeAtomic writes data over path by rename, when path still holds was.
func writeAtomic(path string, was, data []byte) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".structdoc-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, st.Mode().Perm()); err != nil {
		return err
	}
	now, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if Hash(now) != Hash(was) {
		return ErrChanged
	}
	return os.Rename(name, path)
}
