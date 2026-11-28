package render

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

// Spill is the server's half of out_dir (docs/mcpx-protocol.md "Files"):
// each image or audio block's data, each embedded resource's blob, and
// each text (a text block's, an embedded resource's) over inlineMax bytes
// is written into outDir as <tool>-<n>.<ext>, never over a file there. A
// written block keeps its type and mimeType, loses its payload and gains
// Path; res.Files lists the files in content order. inlineMax 0 is
// protocol.DefaultInlineMax. outDir must be absolute and inside one of
// roots (ErrOutside): the writes go through an os.Root at that root, so a
// symlink under it cannot lead out. outDir is made 0700. lim bounds the
// call's files and bytes (ErrTooLarge).
func Spill(res Result, outDir string, roots []string, tool string, inlineMax int, lim Limits) (_ Result, err error) {
	if !filepath.IsAbs(outDir) {
		return res, errors.New("out_dir must be an absolute directory")
	}
	root, rel, err := confine(outDir, roots)
	if err != nil {
		return res, err
	}
	defer root.Close()
	if inlineMax <= 0 {
		inlineMax = protocol.DefaultInlineMax
	}
	if lim.Files <= 0 {
		lim.Files = protocol.DefaultSpillFiles
	}
	if lim.Bytes <= 0 {
		lim.Bytes = protocol.DefaultSpillBytes
	}
	s := &spiller{o: Options{Tool: tool, OutDir: filepath.Clean(outDir)}, root: root, rel: rel, lim: &lim}
	defer func() { // a failed call leaves none of its files
		if err != nil {
			for _, f := range s.files {
				_ = root.Remove(filepath.Join(rel, filepath.Base(f.Path)))
			}
		}
	}()
	blocks := make([]Block, len(res.Content))
	copy(blocks, res.Content)
	for i := range blocks {
		b := &blocks[i]
		switch b.Type {
		case "text":
			if len(b.Text) <= inlineMax {
				continue
			}
			mt := b.MimeType
			if mt == "" {
				mt = "text/plain"
			}
			f, err := s.write(mt, []byte(b.Text))
			if err != nil {
				return res, err
			}
			b.Text, b.Path = "", f.Path
		case "image", "audio":
			if b.Data == "" {
				continue
			}
			raw, err := decode(b.Data, DefaultMaxBytes)
			if err != nil {
				return res, fmt.Errorf("%s block: %w", b.Type, err)
			}
			f, err := s.write(b.MimeType, raw)
			if err != nil {
				return res, err
			}
			b.Data, b.Path = "", f.Path
		case "resource":
			if b.Resource == nil {
				continue
			}
			cp := *b.Resource
			var data []byte
			mt := cp.MimeType
			switch {
			case cp.Blob != "":
				raw, err := decode(cp.Blob, DefaultMaxBytes)
				if err != nil {
					return res, fmt.Errorf("resource %s: %w", cp.URI, err)
				}
				data = raw
			case len(cp.Text) > inlineMax:
				data = []byte(cp.Text)
				if mt == "" {
					mt = "text/plain"
				}
			default:
				continue
			}
			f, err := s.write(mt, data)
			if err != nil {
				return res, err
			}
			cp.Blob, cp.Text, cp.Path = "", "", f.Path
			b.Resource = &cp
		}
	}
	res.Content = blocks
	res.Files = append(append([]File(nil), res.Files...), s.files...)
	return res, nil
}

// Limits bound one Spill: files written and their decoded bytes (0: the
// protocol defaults).
type Limits struct {
	Files int
	Bytes int64
}

// ErrTooLarge is a call whose spill is over its Limits.
var ErrTooLarge = errors.New("the result's files are over the limit")

// ErrOutside is an out_dir that is not inside any allowed root.
var ErrOutside = errors.New("out_dir is outside the allowed directories")

// confine opens the root of roots that dir is inside (lexically, against
// the root as given and with its symlinks resolved; dir also with its
// symlinks resolved when it exists) and returns dir relative to it. The
// root is made 0700 if missing.
func confine(dir string, roots []string) (*os.Root, string, error) {
	dir = filepath.Clean(dir)
	dirs := []string{dir}
	if r, err := filepath.EvalSymlinks(dir); err == nil && r != dir {
		dirs = append(dirs, r)
	}
	for _, base := range roots {
		if base == "" || !filepath.IsAbs(base) {
			continue
		}
		base = filepath.Clean(base)
		bases := []string{base}
		if r, err := filepath.EvalSymlinks(base); err == nil && r != base {
			bases = append(bases, r)
		}
		for _, b := range bases {
			for _, d := range dirs {
				rel, err := filepath.Rel(b, d)
				if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					continue
				}
				if err := os.MkdirAll(base, 0o700); err != nil {
					return nil, "", err
				}
				root, err := os.OpenRoot(base)
				if err != nil {
					return nil, "", err
				}
				return root, rel, nil
			}
		}
	}
	return nil, "", fmt.Errorf("%w: %s", ErrOutside, dir)
}
