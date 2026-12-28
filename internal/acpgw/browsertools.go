package acpgw

// The browser's MCP tools: each acts on the calling session's window, the
// one it owns (got on first use, browserowner.go), and on no other. Actions (navigate, click, type, …) are refused
// while the person has taken over; reading the page, screenshots and
// waiting are not, as they change nothing. Running script asks the person
// first, and so does a form posted to a site the window has not been to
// (browser.go, paused); the tool call waits for the answer.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const browserInstructions = `A browser window the person watches live in their desk, shared with them: they see every action, and can take over (your actions are then refused until they give it back). Start with browser_navigate, then browser_read for the page's text and an outline of its elements with CSS selectors to use in browser_click and browser_type. browser_eval and forms posted to a site the window has not visited ask the person first; the call waits for their answer. The window is this session's alone: no other session acts on it. The person may give it to another session or release it; your next browser call then says so, and the one after gets you a new window. Every tool takes an optional browser: the name of one of the person's named browsers (browser_list lists them), which keep their logins; your window is then one in that browser (a new one; the window you had stays with the person), and using a browser your agent is not allowed in asks the person first. Without browser you stay in the window you have (a throwaway one at first, with no logins); browser "" asks for a throwaway one. Password fields' values are never shown to you, in browser_read or screenshots.`

type toolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any { return map[string]any{"type": "number", "description": desc} }

var readOnly = map[string]any{"readOnlyHint": true}

// toolBrowserList lists the named browsers; toolBrowserListOld is its
// name before 2026-12-17, still answered (not listed). Deprecated.
const (
	toolBrowserList    = "browser_list"
	toolBrowserListOld = "browser_profiles"
)

// browserProp is every tool's optional named browser.
var browserProp = str("act in a window of this named browser (browser_list lists them; \"\" a throwaway window); without it, in the window you have")

func browserTools() []toolDef {
	ts := browserToolDefs()
	for _, t := range ts {
		if p, ok := t.InputSchema["properties"].(map[string]any); ok && t.Name != toolBrowserList {
			p["browser"] = browserProp
		}
	}
	return ts
}

func browserToolDefs() []toolDef {
	return []toolDef{
		{"browser_navigate", "Load a URL in the session's browser window (http or https; a bare host gets https://, localhost http://). Waits for the page to load.",
			obj(map[string]any{"url": str("the URL")}, "url"), nil},
		{"browser_back", "Go back in the window's history.", obj(map[string]any{}), nil},
		{"browser_forward", "Go forward in the window's history.", obj(map[string]any{}), nil},
		{"browser_reload", "Reload the page.", obj(map[string]any{}), nil},
		{"browser_click", "Click an element: by CSS selector, or by its visible text, or at viewport coordinates (x, y in CSS pixels). It is scrolled into view first. Waits for a navigation it starts.",
			obj(map[string]any{"selector": str("a CSS selector (browser_read lists them)"), "text": str("the element's visible text or label"), "x": num("viewport x"), "y": num("viewport y")}), nil},
		{"browser_type", "Type text into an element (by selector, clicked first) or into the focused one. clear empties it first; submit presses Enter after.",
			obj(map[string]any{"text": str("the text"), "selector": str("a CSS selector"), "clear": map[string]any{"type": "boolean"}, "submit": map[string]any{"type": "boolean"}}, "text"), nil},
		{"browser_press", "Press a key, with modifiers: Enter, Tab, Escape, Backspace, ArrowDown, PageDown, a, Control+a, Shift+Tab.",
			obj(map[string]any{"key": str("the key, e.g. Enter or Control+a")}, "key"), nil},
		{"browser_scroll", "Scroll the page (dy down, dx right, in CSS pixels; default one screen down) or scroll an element into view.",
			obj(map[string]any{"dx": num("pixels right"), "dy": num("pixels down"), "selector": str("scroll this element into view instead")}), nil},
		{"browser_read", "The page's URL, title, visible text, and an outline of its headings, links, buttons and form fields, each with a CSS selector.",
			obj(map[string]any{"max_chars": num("cap on the text (default 20000)")}), readOnly},
		{"browser_screenshot", "A PNG screenshot of the window as it is shown (filled password fields painted over).", obj(map[string]any{}), readOnly},
		{toolBrowserList, "The person's named browsers on this host (each keeps its logins), and whether your agent may use each without asking.", obj(map[string]any{}), readOnly},
		{"browser_eval", "Run JavaScript in the page and return its value (JSON); a promise is awaited. The person is asked first, unless they allowed script on this site.",
			obj(map[string]any{"script": str("an expression or an IIFE")}, "script"), nil},
		{"browser_wait", "Wait until a selector matches, a text appears, or the next page load (navigation: true). Default timeout 10s, at most 60s.",
			obj(map[string]any{"selector": str("a CSS selector"), "text": str("text to appear"), "navigation": map[string]any{"type": "boolean"}, "timeout_ms": num("milliseconds")}), readOnly},
	}
}

func toolText(text string) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}
}

func toolErr(text string) map[string]any {
	r := toolText(text)
	r["isError"] = true
	return r
}

// callTool runs a tool on the session's window.
func (h *browserHub) callTool(ctx context.Context, b mcpBinding, name string, args json.RawMessage) map[string]any {
	known := name == toolBrowserListOld
	for _, t := range browserTools() {
		known = known || t.Name == name
	}
	if !known {
		return toolErr("no tool " + name)
	}
	if b.sid == "" {
		return toolErr("the session has not started yet")
	}
	n, noted := h.takeNotice(b.agent, b.sid)
	if noted && n.lost {
		return toolErr(n.text)
	}
	var pa struct {
		Browser *string `json:"browser"`
		// OldBrowser is browser's name before 2026-12-17 ("profile"),
		// read when browser is not given. Deprecated.
		OldBrowser *string `json:"profile"`
	}
	_ = json.Unmarshal(args, &pa)
	if pa.Browser == nil {
		pa.Browser = pa.OldBrowser
	}
	if name == toolBrowserList || name == toolBrowserListOld {
		return h.namedTool(b)
	}
	w, created, err := h.acquire(ctx, b, pa.Browser)
	if err != nil {
		return toolErr("no browser window: " + err.Error())
	}
	if created {
		h.announce(w, "opened")
	}
	w.begin()
	res, err := w.tool(ctx, b, name, args)
	w.end()
	if err != nil {
		return toolErr(err.Error())
	}
	if noted {
		res = prefix(res, n.text)
	}
	return res
}

var errTakenOver = errors.New("the person has taken over this browser window: your actions are refused until they give it back (browser_read, browser_screenshot and browser_wait still work)")

// owned reports whether b's session owns w; a tool on a window another
// session owns is refused.
func (w *bwin) owned(b mcpBinding) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.agent != b.agent || w.sid != b.sid {
		return errNotYours(w)
	}
	return nil
}

// agentMay reports why b's agent may not act now, if it may not.
func (w *bwin) agentMay(b mcpBinding) error {
	if err := w.owned(b); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.gone != "" {
		return errors.New("the browser window closed: " + w.gone)
	}
	if w.driver == "person" {
		return errTakenOver
	}
	return nil
}

type toolArgs struct {
	URL       string   `json:"url"`
	Selector  string   `json:"selector"`
	Text      string   `json:"text"`
	X         *float64 `json:"x"`
	Y         *float64 `json:"y"`
	DX        float64  `json:"dx"`
	DY        *float64 `json:"dy"`
	Clear     bool     `json:"clear"`
	Submit    bool     `json:"submit"`
	Key       string   `json:"key"`
	Script    string   `json:"script"`
	MaxChars  int      `json:"max_chars"`
	Nav       bool     `json:"navigation"`
	TimeoutMS int      `json:"timeout_ms"`
}

func (w *bwin) tool(ctx context.Context, b mcpBinding, name string, raw json.RawMessage) (map[string]any, error) {
	var a toolArgs
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, fmt.Errorf("arguments: %w", err)
		}
	}
	switch name {
	case "browser_read", "browser_screenshot", "browser_wait":
		if err := w.owned(b); err != nil {
			return nil, err
		}
	default:
		if err := w.agentMay(b); err != nil {
			return nil, err
		}
	}
	switch name {
	case "browser_navigate":
		u, err := normalizeURL(a.URL)
		if err != nil {
			return nil, err
		}
		return w.act(ctx, func() error { return w.navigate(ctx, u) })
	case "browser_back":
		return w.act(ctx, func() error { return w.goHistory(ctx, -1) })
	case "browser_forward":
		return w.act(ctx, func() error { return w.goHistory(ctx, 1) })
	case "browser_reload":
		return w.act(ctx, func() error { return w.call(ctx, "Page.reload", nil, nil) })
	case "browser_click":
		var x, y float64
		what := ""
		switch {
		case a.Selector != "" || a.Text != "":
			p, err := w.locate(ctx, a.Selector, a.Text)
			if err != nil {
				return nil, err
			}
			x, y, what = p.X, p.Y, p.Desc
		case a.X != nil && a.Y != nil:
			x, y, what = *a.X, *a.Y, fmt.Sprintf("(%g, %g)", *a.X, *a.Y)
		default:
			return nil, errors.New("give a selector, a text or x and y")
		}
		res, err := w.act(ctx, func() error { return w.click(ctx, x, y) })
		return prefix(res, "Clicked "+what+". "), err
	case "browser_type":
		if a.Selector != "" {
			p, err := w.locate(ctx, a.Selector, "")
			if err != nil {
				return nil, err
			}
			if err := w.click(ctx, p.X, p.Y); err != nil {
				return nil, err
			}
		}
		if a.Clear {
			if _, err := w.eval(ctx, `(() => { const e = document.activeElement; if (!e) return; if ('value' in e) { e.select?.(); e.value = ''; e.dispatchEvent(new Event('input', {bubbles: true})); } else if (e.isContentEditable) e.textContent = ''; })()`); err != nil {
				return nil, err
			}
		}
		if err := w.call(ctx, "Input.insertText", map[string]any{"text": a.Text}, nil); err != nil {
			return nil, err
		}
		if !a.Submit {
			return w.state(ctx, fmt.Sprintf("Typed %d characters. ", utf8.RuneCountInString(a.Text)))
		}
		res, err := w.act(ctx, func() error { return w.press(ctx, "Enter") })
		return prefix(res, fmt.Sprintf("Typed %d characters and pressed Enter. ", utf8.RuneCountInString(a.Text))), err
	case "browser_press":
		res, err := w.act(ctx, func() error { return w.press(ctx, a.Key) })
		return prefix(res, "Pressed "+a.Key+". "), err
	case "browser_scroll":
		if a.Selector != "" {
			if _, err := w.locate(ctx, a.Selector, ""); err != nil {
				return nil, err
			}
		} else {
			dy := 0.0
			if a.DY != nil {
				dy = *a.DY
			} else if a.DX == 0 {
				w.mu.Lock()
				dy = float64(w.vh) * 0.8
				w.mu.Unlock()
			}
			w.mu.Lock()
			cx, cy := float64(w.vw)/2, float64(w.vh)/2
			w.mu.Unlock()
			if err := w.call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": cx, "y": cy, "deltaX": a.DX, "deltaY": dy}, nil); err != nil {
				return nil, err
			}
		}
		time.Sleep(250 * time.Millisecond) // the scroll lands
		pos, _ := w.eval(ctx, `JSON.stringify([scrollX, scrollY, document.documentElement.scrollWidth, document.documentElement.scrollHeight, innerWidth, innerHeight])`)
		var p []float64
		_ = json.Unmarshal([]byte(jsonString(pos)), &p)
		if len(p) == 6 {
			return w.state(ctx, fmt.Sprintf("Scrolled to (%g, %g) of a %gx%g page in a %gx%g window. ", p[0], p[1], p[2], p[3], p[4], p[5]))
		}
		return w.state(ctx, "Scrolled. ")
	case "browser_read":
		return w.read(ctx, a.MaxChars)
	case "browser_screenshot":
		var r struct {
			Data string `json:"data"`
		}
		if err := w.call(ctx, "Page.captureScreenshot", map[string]any{"format": "png"}, &r); err != nil {
			return nil, err
		}
		data, masked, err := w.maskShot(ctx, r.Data)
		if err != nil {
			return nil, fmt.Errorf("the screenshot could not be checked for password fields, so it is not given: %w", err)
		}
		inf := w.info()
		note := ""
		if masked > 0 {
			note = fmt.Sprintf("; %d filled password field(s) painted over", masked)
		}
		return map[string]any{"content": []any{
			map[string]any{"type": "image", "data": data, "mimeType": "image/png"},
			map[string]any{"type": "text", "text": fmt.Sprintf("%s — %s (%dx%d)%s", inf.URL, inf.Title, inf.Width, inf.Height, note)},
		}}, nil
	case "browser_eval":
		if strings.TrimSpace(a.Script) == "" {
			return nil, errors.New("no script")
		}
		origin, why := w.scriptUnasked(b)
		if why == scriptAsk {
			detail := a.Script
			if w.guardedFilled(ctx) {
				detail = "This page holds a filled password field: a script can read it.\n\n" + detail
			}
			switch w.ask(ctx, "script", origin, detail) {
			case "refuse":
				return nil, errors.New("the person refused to run this script")
			}
			if err := w.agentMay(b); err != nil {
				return nil, err
			}
		}
		if why == scriptByWindow || why == scriptBySetting {
			w.noteScript(ctx, origin)
		}
		v, err := w.eval(ctx, a.Script)
		if err != nil {
			return nil, err
		}
		return toolText(truncate(string(v), 20000)), nil
	case "browser_wait":
		return w.wait(ctx, a)
	}
	return nil, errors.New("no tool " + name)
}

func prefix(res map[string]any, p string) map[string]any {
	if res == nil {
		return nil
	}
	if c, ok := res["content"].([]any); ok && len(c) > 0 {
		if t, ok := c[0].(map[string]any); ok && t["type"] == "text" {
			t["text"] = p + t["text"].(string)
		}
	}
	return res
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "\n… (cut)"
}

func jsonString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// state is the window's URL and title as a tool's answer, after p.
func (w *bwin) state(ctx context.Context, p string) (map[string]any, error) {
	w.refresh(ctx)
	inf := w.info()
	s := p + "Now at " + inf.URL
	if inf.Title != "" {
		s += " — " + inf.Title
	}
	if inf.Loading {
		s += " (still loading)"
	}
	return toolText(s), nil
}

// act runs an action and waits for what it set off: a navigation started
// within a moment of it is waited for until it loads (and for as long as
// the person is asked about a form it posts).
func (w *bwin) act(ctx context.Context, f func() error) (map[string]any, error) {
	w.mu.Lock()
	nav, load, stop := w.navCh, w.loadCh, w.stopCh
	refused := w.refused
	w.mu.Unlock()
	if err := f(); err != nil {
		return nil, err
	}
	select {
	case <-nav:
	case <-time.After(400 * time.Millisecond):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-nav:
		w.waitLoad(ctx, load, stop, 15*time.Second)
	default:
	}
	w.mu.Lock()
	refusedNow := w.refused != refused
	w.mu.Unlock()
	note := ""
	if refusedNow {
		note = "The person refused to let the page post a form to a site it had not visited; the request was blocked. "
	}
	return w.state(ctx, note)
}

// waitLoad waits for the page to load (or its loading to stop: a
// navigation that failed or was refused), up to limit, and on while the
// person is being asked something.
func (w *bwin) waitLoad(ctx context.Context, load, stop chan struct{}, limit time.Duration) {
	t := time.NewTimer(limit)
	defer t.Stop()
	for {
		select {
		case <-load:
			return
		case <-stop:
			return
		case <-ctx.Done():
			return
		case <-w.goneCh:
			return
		case <-t.C:
			w.mu.Lock()
			asking := len(w.asks) > 0
			w.mu.Unlock()
			if !asking {
				return
			}
			t.Reset(time.Second)
		}
	}
}

// eval runs script in the page and returns its value as JSON.
func (w *bwin) eval(ctx context.Context, script string) (json.RawMessage, error) {
	var r struct {
		Result struct {
			Type        string          `json:"type"`
			Value       json.RawMessage `json:"value"`
			Description string          `json:"description"`
		} `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := w.call(ctx, "Runtime.evaluate", map[string]any{"expression": script, "awaitPromise": true, "returnByValue": true, "userGesture": true}, &r); err != nil {
		return nil, err
	}
	if r.Exception != nil {
		d := r.Exception.Exception.Description
		if d == "" {
			d = r.Exception.Text
		}
		return nil, errors.New("the script threw: " + d)
	}
	if r.Result.Type == "undefined" {
		return json.RawMessage("null"), nil
	}
	if len(r.Result.Value) == 0 {
		b, _ := json.Marshal(r.Result.Description)
		return b, nil
	}
	return r.Result.Value, nil
}

type located struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Desc  string  `json:"desc"`
	Error string  `json:"error"`
}

// locateJS finds an element by selector or visible text, scrolls it into
// view and answers its centre in viewport coordinates.
const locateJS = `((sel, text) => {
  ` + guardJS + `
  const vis = (e) => { const r = e.getBoundingClientRect(); const s = getComputedStyle(e); return r.width > 0 && r.height > 0 && s.visibility !== 'hidden' && s.display !== 'none'; };
  const name = (e) => (e.getAttribute('aria-label') || e.innerText || (guarded(e) ? '' : e.value) || e.title || e.placeholder || e.alt || '').trim().replace(/\s+/g, ' ');
  let el = null;
  if (sel) {
    try { el = document.querySelector(sel); } catch (err) { return { error: 'not a CSS selector: ' + sel }; }
    if (!el) return { error: 'no element matches ' + sel };
  } else {
    const want = text.trim().replace(/\s+/g, ' ').toLowerCase();
    const cands = [...document.querySelectorAll('a,button,input,select,textarea,summary,label,[role=button],[role=link],[role=tab],[role=menuitem],[role=checkbox],[role=radio],[role=option],[onclick],[tabindex]')].filter(vis);
    el = cands.find((e) => name(e).toLowerCase() === want) || cands.find((e) => name(e).toLowerCase().includes(want));
    if (!el) {
      let best = null;
      for (const e of document.body.querySelectorAll('*')) if (vis(e) && (e.innerText || '').toLowerCase().includes(want) && (!best || best.contains(e))) best = e;
      el = best;
    }
    if (!el) return { error: 'nothing visible says "' + text + '"' };
  }
  el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
  const r = el.getBoundingClientRect();
  const n = name(el).slice(0, 60);
  return { x: r.left + r.width / 2, y: r.top + r.height / 2, desc: el.tagName.toLowerCase() + (n ? ' "' + n + '"' : '') };
})`

func (w *bwin) locate(ctx context.Context, sel, text string) (located, error) {
	args, _ := json.Marshal([]string{sel, text})
	raw, err := w.eval(ctx, locateJS+"(..."+string(args)+")")
	if err != nil {
		return located{}, err
	}
	var p located
	if err := json.Unmarshal(raw, &p); err != nil {
		return located{}, err
	}
	if p.Error != "" {
		return located{}, errors.New(p.Error)
	}
	return p, nil
}

// click is a left click at viewport (x, y).
func (w *bwin) click(ctx context.Context, x, y float64) error {
	for _, e := range []map[string]any{
		{"type": "mouseMoved", "x": x, "y": y},
		{"type": "mousePressed", "x": x, "y": y, "button": "left", "buttons": 1, "clickCount": 1},
		{"type": "mouseReleased", "x": x, "y": y, "button": "left", "buttons": 0, "clickCount": 1},
	} {
		if err := w.call(ctx, "Input.dispatchMouseEvent", e, nil); err != nil {
			return err
		}
	}
	return nil
}

// keyDefs are the named keys: their code, Windows key code, and the text
// they type.
var keyDefs = map[string]struct {
	code string
	vk   int
	text string
}{
	"Enter": {"Enter", 13, "\r"}, "Tab": {"Tab", 9, ""}, "Escape": {"Escape", 27, ""},
	"Backspace": {"Backspace", 8, ""}, "Delete": {"Delete", 46, ""}, "Space": {"Space", 32, " "},
	"ArrowUp": {"ArrowUp", 38, ""}, "ArrowDown": {"ArrowDown", 40, ""}, "ArrowLeft": {"ArrowLeft", 37, ""}, "ArrowRight": {"ArrowRight", 39, ""},
	"Home": {"Home", 36, ""}, "End": {"End", 35, ""}, "PageUp": {"PageUp", 33, ""}, "PageDown": {"PageDown", 34, ""},
}

// CDP's modifier bits.
var modBits = map[string]int{"alt": 1, "control": 2, "ctrl": 2, "meta": 4, "cmd": 4, "command": 4, "shift": 8}

// press presses a key such as "Enter", "a" or "Control+a".
func (w *bwin) press(ctx context.Context, spec string) error {
	parts := strings.Split(spec, "+")
	key := parts[len(parts)-1]
	if key == "" && len(parts) > 1 { // "Control++"
		key = "+"
	}
	mods := 0
	for _, m := range parts[:len(parts)-1] {
		b, ok := modBits[strings.ToLower(m)]
		if !ok {
			if m == "" {
				continue
			}
			return fmt.Errorf("no modifier %q (Alt, Control, Meta, Shift)", m)
		}
		mods |= b
	}
	var code, text string
	var vk int
	if d, ok := keyDefs[key]; ok {
		code, vk, text = d.code, d.vk, d.text
		if key == "Space" {
			key = " "
		}
	} else if r, n := utf8.DecodeRuneInString(key); n == len(key) && n > 0 {
		text = key
		up := strings.ToUpper(key)
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			code, vk = "Key"+up, int(up[0])
		case r >= '0' && r <= '9':
			code, vk = "Digit"+key, int(r)
		}
	} else {
		return fmt.Errorf("no key %q", key)
	}
	if mods&(1|2|4) != 0 {
		text = "" // a shortcut types nothing
	}
	down := map[string]any{"type": "rawKeyDown", "key": key, "code": code, "windowsVirtualKeyCode": vk, "nativeVirtualKeyCode": vk, "modifiers": mods}
	if text != "" {
		down["type"], down["text"], down["unmodifiedText"] = "keyDown", text, text
	}
	if err := w.call(ctx, "Input.dispatchKeyEvent", down, nil); err != nil {
		return err
	}
	return w.call(ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": key, "code": code, "windowsVirtualKeyCode": vk, "nativeVirtualKeyCode": vk, "modifiers": mods}, nil)
}

// readJS is the page as text and an outline of its elements with
// selectors.
const readJS = `((max) => {
  ` + guardJS + `
  const vis = (e) => { const r = e.getBoundingClientRect(); const s = getComputedStyle(e); return r.width > 0 && r.height > 0 && s.visibility !== 'hidden' && s.display !== 'none'; };
  const uniq = (s) => { try { return document.querySelectorAll(s).length === 1; } catch { return false; } };
  const selector = (e) => {
    if (e.id && uniq('#' + CSS.escape(e.id))) return '#' + CSS.escape(e.id);
    const tag = e.tagName.toLowerCase();
    for (const a of ['data-testid', 'name', 'aria-label', 'placeholder']) {
      const v = e.getAttribute(a);
      if (v) { const s = tag + '[' + a + '="' + v.replace(/["\\]/g, '\\$&') + '"]'; if (uniq(s)) return s; }
    }
    if (tag === 'a' && e.getAttribute('href')) { const s = 'a[href="' + e.getAttribute('href').replace(/["\\]/g, '\\$&') + '"]'; if (uniq(s)) return s; }
    const path = [];
    for (let x = e; x && x.nodeType === 1 && x !== document.documentElement; x = x.parentElement) {
      if (x.id && uniq('#' + CSS.escape(x.id))) { path.unshift('#' + CSS.escape(x.id)); break; }
      let i = 1;
      for (let y = x.previousElementSibling; y; y = y.previousElementSibling) if (y.tagName === x.tagName) i++;
      path.unshift(x.tagName.toLowerCase() + ':nth-of-type(' + i + ')');
    }
    return path.join(' > ');
  };
  const roleOf = (e) => {
    const r = e.getAttribute('role');
    if (r) return r;
    const t = e.tagName;
    if (/^H[1-6]$/.test(t)) return 'heading ' + t[1];
    if (t === 'INPUT') { const ty = (e.type || 'text').toLowerCase(); return { checkbox: 'checkbox', radio: 'radio', submit: 'button', button: 'button', reset: 'button', image: 'button', range: 'slider', file: 'file' }[ty] || 'textbox (' + ty + ')'; }
    return { A: 'link', BUTTON: 'button', SELECT: 'combobox', TEXTAREA: 'textbox', IMG: 'img', FORM: 'form', SUMMARY: 'button', NAV: 'navigation', MAIN: 'main', DIALOG: 'dialog' }[t] || t.toLowerCase();
  };
  const nameOf = (e) => {
    let n = e.getAttribute('aria-label') || '';
    if (!n && e.labels && e.labels.length) n = [...e.labels].map((l) => l.innerText).join(' ');
    if (!n && e.tagName !== 'INPUT' && e.tagName !== 'TEXTAREA' && e.tagName !== 'SELECT') n = e.innerText || '';
    if (!n) n = e.getAttribute('placeholder') || e.getAttribute('alt') || e.getAttribute('title') || (e.type === 'submit' ? e.value : '') || '';
    return n.trim().replace(/\s+/g, ' ').slice(0, 80);
  };
  const lines = [];
  const q = 'h1,h2,h3,h4,h5,h6,a[href],button,input:not([type=hidden]),select,textarea,summary,form,img[alt],[role=button],[role=link],[role=tab],[role=checkbox],[role=menuitem],[role=textbox],[contenteditable=""],[contenteditable=true],dialog[open]';
  for (const e of document.querySelectorAll(q)) {
    if (e.tagName !== 'FORM' && !vis(e)) continue;
    if (lines.length >= 400) { lines.push('… (more)'); break; }
    let l = '- ' + roleOf(e);
    const n = nameOf(e);
    if (n) l += ' "' + n + '"';
    if (e.tagName === 'FORM') l += ' (' + (e.getAttribute('method') || 'get').toUpperCase() + ' ' + (e.action || location.href) + ')';
    if ('value' in e && e.tagName !== 'BUTTON' && e.value && e.type !== 'submit') l += guarded(e) ? ' (filled; its value is not shown: a password field)' : ' value="' + String(e.value).slice(0, 80) + '"';
    if (e.checked) l += ' checked';
    if (e.disabled) l += ' disabled';
    if (e.tagName === 'A') l += ' → ' + e.getAttribute('href');
    l += '  [' + selector(e) + ']';
    lines.push(l);
  }
  let text = (document.body ? document.body.innerText : '') || '';
  if (text.length > max) text = text.slice(0, max) + '\n… (cut at ' + max + ' characters of ' + text.length + ')';
  return { url: location.href, title: document.title, text, outline: lines.join('\n') };
})`

func (w *bwin) read(ctx context.Context, max int) (map[string]any, error) {
	if max <= 0 {
		max = 20000
	}
	raw, err := w.eval(ctx, fmt.Sprintf("%s(%d)", readJS, max))
	if err != nil {
		return nil, err
	}
	var p struct {
		URL     string `json:"url"`
		Title   string `json:"title"`
		Text    string `json:"text"`
		Outline string `json:"outline"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return toolText(fmt.Sprintf("URL: %s\nTitle: %s\n\n## Text\n%s\n\n## Outline (role \"name\" [selector])\n%s", p.URL, p.Title, p.Text, p.Outline)), nil
}

// wait waits for a selector, a text or the next load.
func (w *bwin) wait(ctx context.Context, a toolArgs) (map[string]any, error) {
	d := time.Duration(a.TimeoutMS) * time.Millisecond
	if d <= 0 {
		d = 10 * time.Second
	}
	d = min(d, 60*time.Second)
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	if a.Nav {
		w.mu.Lock()
		load := w.loadCh
		w.mu.Unlock()
		select {
		case <-load:
			return w.state(ctx, "Loaded. ")
		case <-ctx.Done():
			return nil, fmt.Errorf("no page load in %s", d)
		case <-w.goneCh:
			return nil, errors.New("the browser window closed")
		}
	}
	var check string
	switch {
	case a.Selector != "":
		b, _ := json.Marshal(a.Selector)
		check = fmt.Sprintf("(() => { try { return !!document.querySelector(%s); } catch { return false; } })()", b)
	case a.Text != "":
		b, _ := json.Marshal(a.Text)
		check = fmt.Sprintf("!!document.body && document.body.innerText.includes(%s)", b)
	default:
		return nil, errors.New("give a selector, a text, or navigation: true")
	}
	for {
		v, err := w.eval(ctx, check)
		if err == nil && string(v) == "true" {
			return w.state(ctx, "Found. ")
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("not there after %s", d)
		case <-w.goneCh:
			return nil, errors.New("the browser window closed")
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// namedTool is browser_list: the named browsers by name, engine, whether
// b's agent may use each without asking, and where b's window is.
func (h *browserHub) namedTool(b mcpBinding) map[string]any {
	ps, err := h.namedList()
	if err != nil {
		return toolErr(err.Error())
	}
	var sb strings.Builder
	if len(ps) == 0 {
		sb.WriteString("No named browsers on this host: the person makes them, in a browser window. Your windows are throwaway (no logins).")
	}
	for _, p := range ps {
		allowed := "asks the person first"
		if slices.Contains(p.Agents, b.agent) {
			allowed = "allowed for " + b.agent
		}
		eng := p.Engine
		if eng == "" {
			eng = "default engine"
		}
		fmt.Fprintf(&sb, "- %s (%s): %s\n", p.Name, eng, allowed)
	}
	if w := h.sessionWindow(b.agent, b.sid); w != nil {
		where := "a throwaway window"
		if w.named != "" {
			where = "a window of browser " + w.named
		}
		fmt.Fprintf(&sb, "\nYour window is %s.", where)
	}
	return toolText(strings.TrimSpace(sb.String()))
}
