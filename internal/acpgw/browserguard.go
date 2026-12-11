package acpgw

// Password guards: what the agent's tools never hand it. browser_read and
// the element names in browser_click's and browser_type's answers leave
// out the values of guarded fields: password inputs, inputs whose
// autocomplete is current-password, new-password or one-time-code, and
// every field of a form that looks like a login (it has a password input,
// or its action, id, name or class says log in, sign in, auth, session,
// password, OTP, 2FA or MFA; best effort). The outline says such a field
// is filled, not what it holds. browser_screenshot paints over the guarded
// fields that hold something (a one-time code shows in clear; a password
// shows as dots, which still tell its length). browser_eval is asked
// first, and the question says when the page holds a filled guarded field,
// since a script can read it; allowing script for a site lets every later
// script there read them too. The screencast and the video show the page
// as the person sees it. Design: docs/dun-acp.md "Password guards".

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

// guardJS defines guarded(e) for the scripts the tools run in a page.
const guardJS = `const loginForm = (f) => {
    if (!f) return false;
    if (f.querySelector('input[type=password i]')) return true;
    const s = [f.getAttribute('action'), f.id, f.getAttribute('name'), typeof f.className === 'string' ? f.className : ''].join(' ');
    return /(^|[^a-z])(log[-_ ]?in|sign[-_ ]?in|auth|authenticate|session|sessions|passw(or)?d|otp|2fa|mfa)([^a-z]|$)/i.test(s);
  };
  const guarded = (e) => {
    if (!e || (e.tagName !== 'INPUT' && e.tagName !== 'TEXTAREA')) return false;
    if ((e.type || '').toLowerCase() === 'password') return true;
    const ac = (e.getAttribute('autocomplete') || '').toLowerCase().split(/\s+/);
    if (ac.includes('current-password') || ac.includes('new-password') || ac.includes('one-time-code')) return true;
    return loginForm(e.form || e.closest('form'));
  };`

// guardRectsJS answers the viewport boxes of the visible guarded fields
// that hold something, and the viewport's width in CSS pixels.
const guardRectsJS = `(() => {
  ` + guardJS + `
  const out = [];
  for (const e of document.querySelectorAll('input, textarea')) {
    if (!guarded(e) || !e.value) continue;
    const r = e.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0 || r.bottom < 0 || r.right < 0 || r.top > innerHeight || r.left > innerWidth) continue;
    out.push([r.left, r.top, r.width, r.height]);
  }
  return { rects: out, width: innerWidth };
})()`

// guardedFilledJS reports whether the page holds a filled guarded field.
const guardedFilledJS = `(() => {
  ` + guardJS + `
  return [...document.querySelectorAll('input, textarea')].some((e) => guarded(e) && !!e.value);
})()`

// maskShot paints over the guarded fields in a PNG screenshot (base64) of
// w's viewport.
func (w *bwin) maskShot(ctx context.Context, data string) (string, int, error) {
	raw, err := w.eval(ctx, guardRectsJS)
	if err != nil {
		return "", 0, err
	}
	var g struct {
		Rects [][4]float64 `json:"rects"`
		Width float64      `json:"width"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		return "", 0, err
	}
	if len(g.Rects) == 0 {
		return data, 0, nil
	}
	b, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return "", 0, err
	}
	src, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return "", 0, err
	}
	img := image.NewRGBA(src.Bounds())
	draw.Draw(img, img.Bounds(), src, src.Bounds().Min, draw.Src)
	scale := 1.0
	if g.Width > 0 {
		scale = float64(img.Bounds().Dx()) / g.Width
	}
	fill := image.NewUniform(color.RGBA{0x55, 0x55, 0x5f, 0xff})
	for _, r := range g.Rects {
		box := image.Rect(int(r[0]*scale)-1, int(r[1]*scale)-1, int((r[0]+r[2])*scale)+1, int((r[1]+r[3])*scale)+1).Intersect(img.Bounds())
		draw.Draw(img, box, fill, image.Point{}, draw.Src)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return "", 0, err
	}
	return base64.StdEncoding.EncodeToString(out.Bytes()), len(g.Rects), nil
}

// guardedFilled reports whether w's page holds a filled guarded field.
func (w *bwin) guardedFilled(ctx context.Context) bool {
	v, err := w.eval(ctx, guardedFilledJS)
	return err == nil && string(v) == "true"
}
