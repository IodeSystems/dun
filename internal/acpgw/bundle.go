package acpgw

// A preview as one self-contained page, for the hostless app
// (docs/dun-acp.md "Links resolve to previews", "Through the relay"). Its
// desk reaches a host only through the relay's end-to-end tunnel, from
// JavaScript; a frame's own requests would go to the relay's origin in the
// clear, and a service worker cannot carry them (it does not control an
// opaque-origin document, checked in Chrome). So the host inlines the
// page's stylesheets, scripts and images, and the desk shows the result in
// a sandboxed srcdoc frame whose CSP allows no network at all.

import (
	"encoding/base64"
	"path"
	"regexp"
	"strings"
)

const bundleMax = 24 << 20 // the page with everything inlined

var (
	linkTag   = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	scriptTag = regexp.MustCompile(`(?is)<script\b([^>]*)\bsrc\s*=\s*["']?([^"'\s>]+)["']?([^>]*)>\s*</script>`)
	imgSrc    = regexp.MustCompile(`(?is)(<(?:img|source|video|audio)\b[^>]*?\bsrc\s*=\s*)(["'])([^"']+)(["'])`)
	attrHref  = regexp.MustCompile(`(?is)\bhref\s*=\s*["']?([^"'\s>]+)`)
	relStyle  = regexp.MustCompile(`(?is)\brel\s*=\s*["']?stylesheet`)
	cssAnyURL = regexp.MustCompile(`(?i)url\(\s*(["']?)([^)"']+)(["']?)\s*\)`)
	cssImport = regexp.MustCompile(`(?i)@import\s+(?:url\()?\s*["']([^"']+)["']\s*\)?\s*;`)
	closeTag  = regexp.MustCompile(`(?i)</(script|style)`)
	styleBlk  = regexp.MustCompile(`(?is)(<style\b[^>]*>)(.*?)(</style>)`)
	mapTag    = regexp.MustCompile(`<script type="importmap">[^<]*</script>`)
)

// bundleCSP: the bundled page loads nothing from anywhere.
const bundleCSP = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data: blob:; media-src data: blob:; font-src data:; style-src 'unsafe-inline' data:; script-src 'unsafe-inline' 'unsafe-eval' data: blob:">`

// local reports whether ref names something under the capability (not
// another site, data: or a fragment), and its path there from a resource
// at from.
func local(ref, from string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "#") || strings.HasPrefix(ref, "//") || strings.Contains(strings.SplitN(ref, "/", 2)[0], ":") {
		return "", false
	}
	ref, _, _ = strings.Cut(ref, "#")
	p, q, _ := strings.Cut(ref, "?")
	var rel string
	if strings.HasPrefix(p, "/") {
		rel = path.Clean(p)
	} else {
		rel = path.Clean("/" + path.Join(path.Dir(from), p))
	}
	rel = strings.TrimPrefix(rel, "/")
	if q != "" {
		rel += "?" + q
	}
	return rel, true
}

func dataURL(ct string, b []byte) string {
	if ct == "" {
		ct = "application/octet-stream"
	}
	ct, _, _ = strings.Cut(ct, ";")
	return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(b)
}

// inline is page (at rest) with what it loads from its capability inlined.
func inline(page []byte, rest string, get func(rel string) ([]byte, string, error)) []byte {
	budget := bundleMax - len(page)
	fetch := func(rel string) ([]byte, string, bool) {
		b, ct, err := get(rel)
		if err != nil || len(b) > budget {
			return nil, "", false
		}
		budget -= len(b)
		return b, ct, true
	}
	var css func(b []byte, from string, depth int) string
	css = func(b []byte, from string, depth int) string {
		s := string(b)
		if depth < 4 {
			s = cssImport.ReplaceAllStringFunc(s, func(m string) string {
				rel, ok := local(cssImport.FindStringSubmatch(m)[1], from)
				if !ok {
					return m
				}
				if b, _, ok := fetch(rel); ok {
					return css(b, rel, depth+1)
				}
				return m
			})
		}
		return cssAnyURL.ReplaceAllStringFunc(s, func(m string) string {
			sm := cssAnyURL.FindStringSubmatch(m)
			rel, ok := local(sm[2], from)
			if !ok {
				return m
			}
			if b, ct, ok := fetch(rel); ok {
				return `url("` + dataURL(ct, b) + `")`
			}
			return m
		})
	}
	safe := func(s string) string { return closeTag.ReplaceAllString(s, `<\/$1`) }
	s := string(page)
	s = linkTag.ReplaceAllStringFunc(s, func(m string) string {
		if !relStyle.MatchString(m) {
			return m
		}
		h := attrHref.FindStringSubmatch(m)
		if h == nil {
			return m
		}
		rel, ok := local(h[1], rest)
		if !ok {
			return m
		}
		b, _, ok := fetch(rel)
		if !ok {
			return m
		}
		return "<style>" + safe(css(b, rel, 0)) + "</style>"
	})
	s = scriptTag.ReplaceAllStringFunc(s, func(m string) string {
		sm := scriptTag.FindStringSubmatch(m)
		rel, ok := local(sm[2], rest)
		if !ok {
			return m
		}
		b, _, ok := fetch(rel)
		if !ok {
			return m
		}
		return "<script" + sm[1] + sm[3] + ">" + safe(string(b)) + "</script>"
	})
	s = imgSrc.ReplaceAllStringFunc(s, func(m string) string {
		sm := imgSrc.FindStringSubmatch(m)
		rel, ok := local(sm[3], rest)
		if !ok {
			return m
		}
		b, ct, ok := fetch(rel)
		if !ok {
			return m
		}
		return sm[1] + sm[2] + dataURL(ct, b) + sm[4]
	})
	// <style> blocks' url()s.
	s = styleBlk.ReplaceAllStringFunc(s, func(m string) string {
		sm := styleBlk.FindStringSubmatch(m)
		return sm[1] + css([]byte(sm[2]), rest, 0) + sm[3]
	})
	// The import map rewriteHTML added means nothing here.
	s = mapTag.ReplaceAllString(s, "")
	if loc := headOpen.FindStringIndex(s); loc != nil {
		return []byte(s[:loc[1]] + bundleCSP + s[loc[1]:])
	}
	return []byte(bundleCSP + s)
}
