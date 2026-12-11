package acpgw

import (
	"bytes"
	"encoding/base64"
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
	pic := func(w, h int, c color.RGBA) []byte {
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
