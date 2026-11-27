package outline

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// Entry is one file of a directory tree: its path below the directory
// (slash separated) and its size.
type Entry struct {
	Rel  string
	Size int64
	// Skipped: Rel is a directory not entered, for this reason (SkipReason);
	// Dirs, Files and Size are what it holds, More when the count stopped
	// at its cap.
	Skipped     string
	Dirs, Files int
	More        bool
}

// Dir is the tree of a directory's files (the caller lists them, ignore
// rules applied). base is the directory as the caller named it; ids are
// base-joined paths, a directory's ending in /, so an id is a path read
// takes. A file's kind is its extension.
func Dir(base string, entries []Entry) *Tree {
	base = strings.TrimSuffix(path.Clean(strings.ReplaceAll(base, "\\", "/")), "/")
	join := func(rel string) string {
		if base == "." || base == "" {
			return rel
		}
		return base + "/" + rel
	}
	root := &Node{Kind: "dir"}
	dirs := map[string]*Node{"": root}
	var dirOf func(rel string) *Node
	dirOf = func(rel string) *Node {
		if n, ok := dirs[rel]; ok {
			return n
		}
		p := dirOf(parentDir(rel))
		n := &Node{Kind: "dir", ID: join(rel) + "/", Seg: path.Base(rel) + "/", quiet: true}
		p.Children = append(p.Children, n)
		dirs[rel] = n
		return n
	}
	files := 0
	for _, e := range entries {
		rel := strings.Trim(e.Rel, "/")
		if rel == "" {
			continue
		}
		if e.Skipped != "" {
			n := dirOf(rel)
			n.skipped, n.Note, n.Size = true, skipNote(e), e.Size
			continue
		}
		p := dirOf(parentDir(rel))
		kind := strings.TrimPrefix(path.Ext(rel), ".")
		if kind == "" {
			kind = "file"
		}
		p.Children = append(p.Children, &Node{Kind: kind, ID: join(rel), Seg: path.Base(rel), Size: e.Size, quiet: true})
		files++
	}
	var total func(n *Node) (int64, int)
	total = func(n *Node) (int64, int) {
		if n.skipped {
			return 0, 0 // not counted in its parent's: not listed
		}
		if n.Kind != "dir" {
			return n.Size, 1
		}
		var size int64
		count := 0
		sort.SliceStable(n.Children, func(i, j int) bool {
			a, b := n.Children[i], n.Children[j]
			if (a.Kind == "dir") != (b.Kind == "dir") {
				return a.Kind == "dir"
			}
			return a.Seg < b.Seg
		})
		for _, c := range n.Children {
			s, k := total(c)
			size += s
			count += k
		}
		n.Size = size
		n.Note = plural(count, "file")
		return size, count
	}
	total(root)
	name := base
	if name == "" {
		name = "."
	}
	return &Tree{Path: name + "/", Format: "dir", Size: root.Size, Root: root}
}

func parentDir(rel string) string {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return ""
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return fmt.Sprintf("%d %ss", n, w)
}

// List is one level of a directory tree, as ls shows it: a line per
// entry, directories first and ending in /, a file's size, a directory's
// file count and size. Past MaxChildren entries, ShowChildren of them and
// "… N more: X dirs, Y files".
func List(t *Tree, s Settings) string {
	var b strings.Builder
	dirs, files := 0, 0
	for _, c := range t.Root.Children {
		if c.Kind == "dir" {
			dirs++
		} else {
			files++
		}
	}
	fmt.Fprintf(&b, "%s: %s, %s", t.Path, plural(dirs, "dir"), plural(files, "file"))
	if t.Root.Size > 0 {
		fmt.Fprintf(&b, " (%s under it, %s)", t.Root.Note, humanSize(t.Root.Size))
	}
	shown := t.Root.Children
	if len(shown) > s.MaxChildren {
		shown = shown[:s.ShowChildren]
	}
	for _, c := range shown {
		if c.skipped {
			fmt.Fprintf(&b, "\n%s  %s", c.Seg, c.Note)
		} else if c.Kind == "dir" {
			fmt.Fprintf(&b, "\n%s  %s %s", c.Seg, c.Note, humanSize(c.Size))
		} else {
			fmt.Fprintf(&b, "\n%s  %s", c.Seg, humanSize(c.Size))
		}
	}
	if rest := t.Root.Children[len(shown):]; len(rest) > 0 {
		rd := 0
		for _, c := range rest {
			if c.Kind == "dir" {
				rd++
			}
		}
		fmt.Fprintf(&b, "\n… %d more: %s, %s", len(rest), plural(rd, "dir"), plural(len(rest)-rd, "file"))
	}
	return b.String()
}
