package acpgw

import (
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tinyPNG is a 1×1 PNG.
var tinyPNG, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")

func getImage(t *testing.T, url string) (int, http.Header, []byte) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer tok")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, r.Header, b
}

func TestFsImage(t *testing.T) {
	root, outside := tree(t)
	base := filepath.Dir(root)
	tmp, home := filepath.Join(base, "tmp"), filepath.Join(base, "home")
	oldTmp, oldHome := imageTmp, imageHome
	imageTmp, imageHome = func() string { return tmp }, func() string { return home }
	t.Cleanup(func() { imageTmp, imageHome = oldTmp, oldHome })
	write := func(p string, b []byte) string {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	inRoot := write(filepath.Join(root, "shot.png"), tinyPNG)
	inIso := write(filepath.Join(tmp, "dun-abc", "mcp-out", "browser_screenshot-2.png"), tinyPNG)
	inOut := write(filepath.Join(home, "mcp-out", "x.png"), tinyPNG)
	otherTmp := write(filepath.Join(tmp, "other", "x.png"), tinyPNG)
	outsidePNG := write(filepath.Join(outside, "x.png"), tinyPNG)
	svg := write(filepath.Join(root, "d.svg"), []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	fakeSVG := write(filepath.Join(root, "t.svg"), []byte("just text"))
	big := write(filepath.Join(root, "big.png"), append(append([]byte{}, tinyPNG...), make([]byte, maxImage)...))

	srv, hs := newTestServer(t)
	d := dial(t, hs)
	d.init()
	d.newSessionIn(root)

	for _, p := range []string{inRoot, inIso, inOut} {
		c, h, b := getImage(t, hs.URL+"/fs/image"+q(p))
		if c != 200 || h.Get("Content-Type") != "image/png" || len(b) != len(tinyPNG) || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: %d %v %d bytes", p, c, h, len(b))
		}
	}
	// Through a host route too (the relay's path on the far side).
	if c, _, _ := getImage(t, hs.URL+"/h/"+srv.Name+"/fs/image"+q(inRoot)); c != 200 {
		t.Errorf("host route: %d", c)
	}
	// Outside the roots and dun's output places too: the person's desk
	// shows what the host user can read (personRoots).
	for _, p := range []string{otherTmp, outsidePNG, filepath.Join(root, "leakdir", "x.png"), filepath.Join(tmp, "dun-abc", "..", "other", "x.png")} {
		if c, _, b := getImage(t, hs.URL+"/fs/image"+q(p)); c != 200 {
			t.Errorf("%s: %d %s, want 200", p, c, b)
		}
	}
	// Not an image: a text file, an "SVG" that is not one.
	for _, p := range []string{filepath.Join(root, "a.txt"), fakeSVG} {
		if c, _, _ := getImage(t, hs.URL+"/fs/image"+q(p)); c != http.StatusUnsupportedMediaType {
			t.Errorf("%s: %d, want 415", p, c)
		}
	}
	c, h, _ := getImage(t, hs.URL+"/fs/image"+q(svg))
	if c != 200 || h.Get("Content-Type") != "image/svg+xml" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("svg: %d %v", c, h)
	}
	c, h, _ = getImage(t, hs.URL+"/fs/image"+q(big))
	if c != http.StatusRequestEntityTooLarge || h.Get("X-Size") == "" {
		t.Errorf("big: %d %v", c, h)
	}
	if c, _, _ := getImage(t, hs.URL+"/fs/image"+q(filepath.Join(root, "none.png"))); c != http.StatusNotFound {
		t.Errorf("missing: %d", c)
	}
}
