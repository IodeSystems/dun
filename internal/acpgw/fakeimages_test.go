package acpgw

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
)

// fakeImages answers the fake agent's "images DIR" (the desk's e2e of
// image previews): a tool call whose content is an image block, a command
// whose output names an image file it wrote in DIR (dun's mcp.call label
// and readfile line), and a message with an image block, a data: image, a
// remote Markdown image and a link to a remote image.
func fakeImages(send func(map[string]any), sid, dir string) {
	shot := pic(640, 300, color.RGBA{200, 255, 0, 255})
	path := filepath.Join(dir, "browser_screenshot-2.png")
	_ = os.WriteFile(path, pic(1600, 740, color.RGBA{30, 200, 0, 255}), 0o644)
	tc := func(u map[string]any) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid, "update": u}})
	}
	b64 := base64.StdEncoding.EncodeToString
	tc(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "img1", "title": "browser_screenshot", "kind": "other", "status": "completed",
		"content": []any{
			map[string]any{"type": "content", "content": map[string]any{"type": "image", "mimeType": "image/png", "data": b64(shot)}},
			map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "https://example.com/ — Example (640x300)"}},
		}})
	tc(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "img2", "title": "dunctl mcp dun-acp-browser browser_screenshot", "kind": "execute", "status": "completed",
		"rawInput": map[string]any{"command": "dunctl mcp dun-acp-browser browser_screenshot"},
		"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text",
			"text": "https://example.com/ — Example (1600x740)\n[image image/png 4.4MB → " + path + "]\n"}}}})
	tc(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "img3", "title": "Read " + filepath.Base(path), "kind": "read", "status": "completed",
		"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text",
			"text": path + ": image/png, 1600×740, 4.4MB → image/jpeg, 1600×740, 366.7KB"}}}})
	msg := func(c map[string]any) {
		tc(map[string]any{"sessionUpdate": "agent_message_chunk", "content": c})
	}
	msg(map[string]any{"type": "text", "text": "The screenshot:\n\n"})
	msg(map[string]any{"type": "image", "mimeType": "image/png", "data": b64(pic(320, 160, color.RGBA{255, 120, 0, 255}))})
	msg(map[string]any{"type": "text", "text": "\n\nA data image: ![dot](data:image/png;base64," + b64(pic(48, 48, color.RGBA{0, 255, 0, 255})) + ")\n\n" +
		"![Mona Lisa](https://upload.wikimedia.org/wikipedia/commons/thumb/e/ec/Mona_Lisa.jpg/320px-Mona_Lisa.jpg)\n\n" +
		"And [the photo](https://upload.wikimedia.org/wikipedia/commons/a/a9/Example.jpg), and the file ![shot](" + path + ").\n"})
}

// pic is a w×h PNG: a gradient from c, so each image is told apart.
func pic(w, h int, c color.RGBA) []byte {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.Set(x, y, color.RGBA{c.R, uint8(int(c.G) * x / w), uint8(255 * y / h), 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, m)
	return b.Bytes()
}

// fakeGallery answers "gallery DIR" (the desk's e2e of several images): a
// tool call with five image blocks (a grid, "Show 1 more"), a command
// naming two image files it wrote in DIR (two side by side), a message with
// three image blocks and a web image (two by two, one a placeholder), and a
// call with one image (a thumbnail, no grid).
func fakeGallery(send func(map[string]any), sid, dir string) {
	tc := func(u map[string]any) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid, "update": u}})
	}
	b64 := base64.StdEncoding.EncodeToString
	block := func(w, h int, c color.RGBA) map[string]any {
		return map[string]any{"type": "content", "content": map[string]any{"type": "image", "mimeType": "image/png", "data": b64(pic(w, h, c))}}
	}
	colors := []color.RGBA{{255, 0, 0, 255}, {255, 160, 0, 255}, {40, 255, 0, 255}, {0, 120, 0, 255}, {160, 40, 0, 255}}
	var shots []any
	for i, c := range colors {
		shots = append(shots, block(480+i*40, 300+i*20, c))
	}
	tc(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "gal1", "title": "screenshots", "kind": "other", "status": "completed", "content": shots})
	var out string
	for i, c := range []color.RGBA{{0, 200, 0, 255}, {220, 220, 0, 255}} {
		p := filepath.Join(dir, fmt.Sprintf("gallery-%d.png", i+1))
		_ = os.WriteFile(p, pic(1200+200*i, 700, c), 0o644)
		out += fmt.Sprintf("[image image/png 1MB → %s]\n", p)
	}
	tc(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "gal2", "title": "dunctl mcp shots", "kind": "execute", "status": "completed",
		"rawInput": map[string]any{"command": "dunctl mcp shots"},
		"content":  []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": out}}}})
	msg := func(c map[string]any) { tc(map[string]any{"sessionUpdate": "agent_message_chunk", "content": c}) }
	msg(map[string]any{"type": "text", "text": "Before and after:\n\n"})
	for _, c := range []color.RGBA{{90, 90, 0, 255}, {0, 255, 0, 255}, {255, 255, 0, 255}} {
		msg(map[string]any{"type": "image", "mimeType": "image/png", "data": b64(pic(400, 260, c))})
	}
	msg(map[string]any{"type": "resource_link", "uri": "https://upload.wikimedia.org/wikipedia/commons/x/xx/Remote.png", "name": "Remote.png"})
	tc(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "gal3", "title": "one screenshot", "kind": "other", "status": "completed",
		"content": []any{block(500, 280, color.RGBA{0, 60, 0, 255})}})
}

// fakePreviews answers "previews DIR PORT" (the desk's e2e of links that
// resolve to previews, docs/dun-acp.md): it writes a screenshot, a page
// with its stylesheet, script and image, and a text file in DIR (the
// session's folder), then names them as a model would: in inline code,
// relative, path:line, a loopback URL in prose and in a dev server's
// output, and a path that is not there.
func fakePreviews(send func(map[string]any), sid, dir, port string) {
	_ = os.MkdirAll(filepath.Join(dir, "site", "img"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "shot.png"), pic(800, 400, color.RGBA{40, 120, 255, 255}), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "site", "index.html"), []byte(`<!doctype html><html><head><title>Report</title><link rel="stylesheet" href="style.css"></head>`+
		`<body><h1 id="h">Report</h1><img src="img/logo.png" width="120"><p id="js">script did not run</p><script src="app.js"></script></body></html>`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "site", "style.css"), []byte("body { background: rgb(255, 240, 200); font-family: sans-serif; } h1 { color: rgb(200, 30, 30); }"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "site", "app.js"), []byte(`document.getElementById("js").textContent = "script ran";`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "site", "img", "logo.png"), pic(120, 60, color.RGBA{0, 160, 80, 255}), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("one\ntwo\nthe third line\nfour\nfive\n"), 0o644)
	up := func(u map[string]any) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid, "update": u}})
	}
	up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "dev1", "title": "npm run dev", "kind": "execute", "status": "completed",
		"rawInput": map[string]any{"command": "npm run dev"},
		"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text",
			"text": "  VITE v5.4.0  ready in 312 ms\n\n  ➜  Local:   http://localhost:" + port + "/\n  ➜  Network: use --host to expose\n"}}}})
	up(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "I saved the screenshot to `" + dir + "/shot.png`. " +
		"The report is `site/index.html`, the notes' third line is notes.txt:3, and the dev server runs at localhost:" + port + ". " +
		"The old capture `" + dir + "/gone.png` was removed.\n"}})
}
