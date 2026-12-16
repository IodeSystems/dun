package hostshare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/dundpeer"
)

// The owner's side: share.list and share.http from its peers.

// listHandler is share.list: the offers made to the asker.
func (h *Host) listHandler(_ context.Context, l *dundpeer.Link, _ json.RawMessage) (any, error) {
	caller := l.Peer().Name
	self := h.peers.Name()
	day := dayOf(h.now())
	out := []listed{}
	for _, o := range h.Offers() {
		if !o.allows(caller) {
			continue
		}
		z := h.zdrTerms(o)
		out = append(out, listed{Kind: o.Kind, Name: o.Name, Models: o.Models, CapUSD: o.CapUSD, ZDR: z.How != "", ZDRTerms: z,
			Today: h.meter.get(day, caller, o.Subject(self))})
	}
	return out, nil
}

// zdrTerms is the owner's ZDR answer for offer o: its provider's, by this
// host's config; none for an MCP server or a provider gone.
func (h *Host) zdrTerms(o Offer) ZDRTerms {
	if o.Kind != KindProvider {
		return ZDRTerms{}
	}
	up, ok := h.provider(o.Name)
	if !ok {
		return ZDRTerms{}
	}
	return up.ZDR
}

// errWithdrawn ends a call whose offer was taken back (or no longer names
// its caller) while it ran.
type errWithdrawn struct{ self, name, caller string }

func (e errWithdrawn) Error() string {
	return fmt.Sprintf("%s stopped sharing %s with %s", e.self, e.name, e.caller)
}

// httpHandler is share.http: one HTTP exchange with an offer, checked
// here against the offer as it is now.
func (h *Host) httpHandler(ctx context.Context, l *dundpeer.Link, raw json.RawMessage, s *dundpeer.Stream) error {
	var hd callHead
	if err := json.Unmarshal(raw, &hd); err != nil {
		return fmt.Errorf("share.http: %w", err)
	}
	caller := l.Peer().Name
	self := h.peers.Name()
	o, ok := h.offer(hd.Kind, hd.Name)
	if !ok || !o.allows(caller) {
		return refuse(s, http.StatusForbidden, "not_shared", fmt.Sprintf("%s does not share %s %s with %s", self, hd.Kind, hd.Name, caller))
	}
	subject := o.Subject(self)
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	untrack, ok := h.track(subject, caller, cancel)
	if !ok {
		return refuse(s, http.StatusServiceUnavailable, "stopping", self+" is stopping")
	}
	defer untrack()
	go func() { // the caller hung up: the call stops here too
		select {
		case <-s.Done():
			cancel()
		case <-cctx.Done():
		}
	}()
	var err error
	switch o.Kind {
	case KindProvider:
		err = h.serveProvider(cctx, s, o, hd, caller, subject)
	case KindMCP:
		err = h.serveMCP(cctx, s, o, hd, caller, subject)
	}
	if err != nil && cctx.Err() != nil && ctx.Err() == nil {
		select {
		case <-s.Done():
		default:
			if cur, ok := h.offer(o.Kind, o.Name); !ok || !cur.allows(caller) {
				return errWithdrawn{self: self, name: o.Name, caller: caller}
			}
		}
	}
	return err
}

// refuse answers the call with status and an OpenAI-shaped error, which an
// MCP client shows as the body of a failed HTTP call.
func refuse(s *dundpeer.Stream, status int, code, msg string) error {
	b, _ := json.Marshal(map[string]any{"error": map[string]any{"message": msg, "type": code, "code": status}})
	if err := writeJSONTagged(s, tagHead, respHead{Status: status, Header: map[string]string{"Content-Type": "application/json"}}); err != nil {
		return err
	}
	return writeTagged(s, tagBody, b)
}

// providerPaths are what a caller may reach on a provider: the calls a
// model client makes, never an admin or key endpoint the owner's key
// would open.
var providerPaths = []string{"/models", "/chat/completions", "/completions", "/embeddings", "/responses", "/messages"}

func providerPathOK(p string) bool {
	return slices.Contains(providerPaths, p) || (strings.HasPrefix(p, "/models/") && !strings.Contains(p[len("/models/"):], "/"))
}

func (h *Host) serveProvider(ctx context.Context, s *dundpeer.Stream, o Offer, hd callHead, caller, subject string) error {
	self := h.peers.Name()
	up, ok := h.provider(o.Name)
	if !ok {
		return refuse(s, http.StatusNotFound, "no_provider", fmt.Sprintf("%s has no provider %s any more", self, o.Name))
	}
	if !providerPathOK(hd.Path) {
		return refuse(s, http.StatusForbidden, "path_not_shared", fmt.Sprintf("%s shares %s's model calls, not %s", self, o.Name, hd.Path))
	}
	day := dayOf(h.now())
	if used := h.meter.get(day, caller, subject); used.USD >= o.CapUSD {
		h.meter.add(day, caller, subject, Use{Refused: 1})
		return refuse(s, http.StatusTooManyRequests, "cap_reached", fmt.Sprintf("%s has used its $%.2f a day on %s's %s ($%.2f today); refused until tomorrow", caller, o.CapUSD, self, o.Name, used.USD))
	}
	body, err := readBody(s, maxRequest)
	if err != nil {
		return err
	}
	if hd.Method == http.MethodPost && len(body) > 0 {
		var m struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &m)
		if m.Model != "" && !o.allowsModel(m.Model) {
			h.meter.add(day, caller, subject, Use{Refused: 1})
			return refuse(s, http.StatusForbidden, "model_not_shared", fmt.Sprintf("%s shares %s with %s for %s, not %s", self, o.Name, caller, strings.Join(o.Models, ", "), m.Model))
		}
		// Zero data retention, the owner's call by its own config: a call
		// asking for it goes to a model that honours it here (with
		// OpenRouter's field, for an upstream that enforces it) or one
		// this host's person blessed (as it is, unasked); else refused. A
		// call that does not ask (the person confirmed the model without
		// ZDR on the user's host: its /p/ route) is never refused for it.
		if hd.ZDR {
			switch {
			case up.ZDR.honours(m.Model):
				if up.ZDR.Field {
					if nb, ok := datapolicy.AddField(body, llm.DataPolicyZDR); ok {
						body = nb
					}
				}
			case up.ZDR.blessed(m.Model):
			default:
				h.meter.add(day, caller, subject, Use{Refused: 1})
				return refuse(s, http.StatusForbidden, "zdr_not_honoured", fmt.Sprintf("this session asks for zero data retention, and %s can't honour it on %s for %s", self, o.Name, orModel(m.Model)))
			}
		}
	} else if hd.ZDR && hd.Method == http.MethodPost && up.ZDR.How == "" && !up.ZDR.Blessed {
		h.meter.add(day, caller, subject, Use{Refused: 1})
		return refuse(s, http.StatusForbidden, "zdr_not_honoured", fmt.Sprintf("this session asks for zero data retention, and %s can't honour it on %s", self, o.Name))
	}
	u := strings.TrimRight(up.URL, "/") + hd.Path
	if hd.Query != "" {
		u += "?" + hd.Query
	}
	req, err := http.NewRequestWithContext(ctx, hd.Method, u, bytes.NewReader(body))
	if err != nil {
		return refuse(s, http.StatusBadRequest, "bad_request", err.Error())
	}
	for _, k := range []string{"Content-Type", "Accept"} {
		if v := hd.Header[k]; v != "" {
			req.Header.Set(k, v)
		}
	}
	if up.Key != "" {
		req.Header.Set("Authorization", "Bearer "+up.Key)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return refuse(s, http.StatusBadGateway, "provider_unreachable", fmt.Sprintf("%s could not reach its provider %s: %s", self, o.Name, scrub(err.Error(), up.Key)))
	}
	defer resp.Body.Close()
	if hd.Path == "/models" && resp.StatusCode == http.StatusOK {
		b, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		if err != nil {
			return err
		}
		b = markModels(b, o.Models, up.ZDR)
		if err := writeJSONTagged(s, tagHead, respHead{Status: resp.StatusCode, Header: map[string]string{"Content-Type": "application/json"}}); err != nil {
			return err
		}
		return writeTagged(s, tagBody, b)
	}
	sc := &usageScan{sse: strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream")}
	err = relay(s, resp, sc)
	use := sc.use()
	use.Calls = 1
	if c, perr := strconv.ParseFloat(resp.Header.Get("X-Litellm-Response-Cost"), 64); perr == nil && c > 0 {
		use.USD = c
	}
	h.meter.add(day, caller, subject, use)
	return err
}

// scrub takes secret out of an error's text (a URL with a key in it).
func scrub(text, secret string) string {
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "…")
}

// relay sends resp as the answer: its head, then its body in pieces,
// each also written to tee when set.
func relay(s *dundpeer.Stream, resp *http.Response, tee io.Writer) error {
	if err := writeJSONTagged(s, tagHead, respHead{Status: resp.StatusCode, Header: pick(resp.Header.Get, respHeaders)}); err != nil {
		return err
	}
	buf := make([]byte, chunk)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if tee != nil {
				_, _ = tee.Write(buf[:n])
			}
			if werr := writeTagged(s, tagBody, buf[:n]); werr != nil {
				return werr
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func orModel(m string) string {
	if m == "" {
		return "this request"
	}
	return m
}

// markModels keeps only the offered models in a /models answer (keep; none
// is all) and puts the owner's ZDR answer on each: dun_zdr (the model
// honours it here) and dun_blessed (this host's person blessed it), which
// the user's dun reads as its marks (dunconfig ModelFacts).
func markModels(b []byte, keep []string, z ZDRTerms) []byte {
	var v map[string]any
	if json.Unmarshal(b, &v) != nil {
		return b
	}
	data, _ := v["data"].([]any)
	out := []any{}
	for _, d := range data {
		if m, _ := d.(map[string]any); m != nil {
			id, _ := m["id"].(string)
			if len(keep) > 0 && !slices.Contains(keep, id) {
				continue
			}
			m["dun_zdr"] = z.honours(id)
			if z.blessed(id) {
				m["dun_blessed"] = true
			}
			out = append(out, m)
		}
	}
	v["data"] = out
	nb, err := json.Marshal(v)
	if err != nil {
		return b
	}
	return nb
}

// usageScan finds the usage in a provider's answer: the body's usage (a
// JSON answer), or the last usage of an event stream's chunks.
type usageScan struct {
	sse  bool
	buf  []byte
	last usageBody
	seen bool
}

type usageBody struct {
	Prompt     int64    `json:"prompt_tokens"`
	Completion int64    `json:"completion_tokens"`
	Input      int64    `json:"input_tokens"`
	Output     int64    `json:"output_tokens"`
	Cost       *float64 `json:"cost"`
}

const usageBufMax = 8 << 20

func (u *usageScan) Write(p []byte) (int, error) {
	if !u.sse {
		if len(u.buf)+len(p) <= usageBufMax {
			u.buf = append(u.buf, p...)
		}
		return len(p), nil
	}
	u.buf = append(u.buf, p...)
	for {
		i := bytes.IndexByte(u.buf, '\n')
		if i < 0 {
			if len(u.buf) > usageBufMax {
				u.buf = nil
			}
			return len(p), nil
		}
		line := bytes.TrimSpace(u.buf[:i])
		u.buf = u.buf[i+1:]
		if d, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			u.take(bytes.TrimSpace(d))
		}
	}
}

func (u *usageScan) take(b []byte) {
	var v struct {
		Usage    *usageBody `json:"usage"`
		Response *struct {
			Usage *usageBody `json:"usage"`
		} `json:"response"`
	}
	if json.Unmarshal(b, &v) != nil {
		return
	}
	if v.Usage == nil && v.Response != nil {
		v.Usage = v.Response.Usage
	}
	if v.Usage != nil {
		u.last, u.seen = *v.Usage, true
	}
}

func (u *usageScan) use() Use {
	if !u.sse {
		u.take(u.buf)
	}
	if !u.seen {
		return Use{}
	}
	out := Use{Prompt: u.last.Prompt + u.last.Input, Completion: u.last.Completion + u.last.Output}
	if u.last.Cost != nil && *u.last.Cost > 0 {
		out.USD = *u.last.Cost
	}
	return out
}

// serveMCP is one HTTP exchange with an MCP server offered here: a remote
// server's through to it (its bearer and headers added here), a command's
// or an image's through the stdio sessions this host runs.
func (h *Host) serveMCP(ctx context.Context, s *dundpeer.Stream, o Offer, hd callHead, caller, subject string) error {
	self := h.peers.Name()
	def, ok := h.mcp(o.Name)
	if !ok {
		return refuse(s, http.StatusNotFound, "no_server", fmt.Sprintf("%s has no MCP server %s any more", self, o.Name))
	}
	if hd.Method == http.MethodPost {
		h.meter.add(dayOf(h.now()), caller, subject, Use{Calls: 1})
	}
	if def.URL == "" {
		return h.stdio.serve(ctx, s, subject, caller, def, hd)
	}
	body, err := readBody(s, maxRequest)
	if err != nil {
		return err
	}
	u := os.ExpandEnv(def.URL)
	if hd.Query != "" {
		u += "?" + hd.Query
	}
	req, err := http.NewRequestWithContext(ctx, hd.Method, u, bytes.NewReader(body))
	if err != nil {
		return refuse(s, http.StatusBadRequest, "bad_request", err.Error())
	}
	for k, v := range hd.Header {
		if slices.Contains(reqHeaders, k) {
			req.Header.Set(k, v)
		}
	}
	for k, v := range def.Headers {
		req.Header.Set(k, os.ExpandEnv(v))
	}
	secret := os.ExpandEnv(def.Bearer)
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return refuse(s, http.StatusBadGateway, "server_unreachable", fmt.Sprintf("%s could not reach its MCP server %s: %s", self, o.Name, scrub(err.Error(), secret)))
	}
	defer resp.Body.Close()
	return relay(s, resp, nil)
}
