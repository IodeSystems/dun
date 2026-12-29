package acpgw

// GET /fs/image?path=FILE: an image file's bytes, for the desk's previews
// of images a session's tools wrote (docs/dun-acp.md, "Images"). Only an
// image is served (its bytes say so: PNG, JPEG, GIF, WebP, …, or an SVG
// by its name and its <svg>), at most maxImage, from a session root or
// from where dun's tools put their output: dun's isolation tmps (in this
// user's run dirs, ctl.RunDirs, where mcp.call writes a screenshot; before
// v0.27 $TMPDIR/dun-*) and $DUN_HOME's mcp-out and images.

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/internal/ctl"
)

// maxImage bounds an image the desk previews.
const maxImage = 20 << 20

// Where dun's tools write images, besides the session roots; vars for tests.
var (
	imageTmp     = os.TempDir
	imageHome    = dunHomeDir
	imageRunDirs = ctl.RunDirs
)

// dunHomeDir is $DUN_HOME, else ~/.dun.
func dunHomeDir() string {
	if h := os.Getenv("DUN_HOME"); h != "" {
		return h
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".dun")
	}
	return ""
}

// confineImage is confine with dun's output places as roots too: the home's
// mcp-out and images, and in the temp dir its dun-* directories only.
func confineImage(p string, roots []string) (string, error) {
	extra := append([]string{}, roots...)
	extra = append(extra, imageRunDirs()...)
	if h := imageHome(); h != "" {
		extra = append(extra, filepath.Join(h, "mcp-out"), filepath.Join(h, "images"))
	}
	if real, err := confine(p, extra); err == nil {
		return real, nil
	}
	real, err := resolve(p)
	if err != nil || !filepath.IsAbs(p) {
		return "", fmt.Errorf("%s: %w", p, errOutside)
	}
	if tmp, err := filepath.EvalSymlinks(imageTmp()); err == nil && within(tmp, real) && real != tmp {
		rel, _ := filepath.Rel(tmp, real)
		first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		if strings.HasPrefix(first, "dun-") {
			return real, nil
		}
	}
	return "", fmt.Errorf("%s: %w", p, errOutside)
}

// imageType is the image's content type from its bytes ("" when it is not
// one); an SVG is known by its name and an <svg> near its start.
func imageType(name string, b []byte) string {
	ct := http.DetectContentType(b)
	if strings.HasPrefix(ct, "image/") && ct != "image/svg+xml" {
		return ct
	}
	if strings.EqualFold(filepath.Ext(name), ".svg") {
		head := b
		if len(head) > 4096 {
			head = head[:4096]
		}
		if bytes.Contains(bytes.ToLower(head), []byte("<svg")) {
			return "image/svg+xml"
		}
	}
	return ""
}

func (s *Server) fsImage(w http.ResponseWriter, p string) {
	real, err := confineImage(p, s.personRoots()) // the desk's: what /fs/file reads (files.go personRoots)
	if err != nil {
		fileError(w, err)
		return
	}
	serveImage(w, real)
}

// serveImage writes the image at real (resolved and confined by the
// caller), with the headers every image the desk shows gets.
func serveImage(w http.ResponseWriter, real string) {
	f, err := os.Open(real)
	if err != nil {
		fileError(w, err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		fileError(w, err)
		return
	}
	if fi.IsDir() {
		http.Error(w, real+": a directory", http.StatusBadRequest)
		return
	}
	if fi.Size() > maxImage {
		w.Header().Set("X-Size", fmt.Sprint(fi.Size()))
		http.Error(w, fmt.Sprintf("larger than %d MiB", maxImage>>20), http.StatusRequestEntityTooLarge)
		return
	}
	b, err := io.ReadAll(io.LimitReader(f, maxImage+1))
	if err != nil {
		fileError(w, err)
		return
	}
	if len(b) > maxImage {
		http.Error(w, fmt.Sprintf("larger than %d MiB", maxImage>>20), http.StatusRequestEntityTooLarge)
		return
	}
	ct := imageType(real, b)
	if ct == "" {
		http.Error(w, "not an image", http.StatusUnsupportedMediaType)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("X-Content-Type-Options", "nosniff")
	// Opened on its own, an SVG runs nothing and loads nothing.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("Cache-Control", "private, no-cache")
	_, _ = w.Write(b)
}
