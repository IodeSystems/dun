package acpgw

// Watches and living artifacts in the desk (docs/dun-acp.md "Watches and
// artifacts in the desk"; docs/sessions.md "Watches and artifacts"). The
// gateway runs its own plans' items (plansvc.Live, hosted by taskHub) and
// asks dund for a dun session's (proto.PlanLive on its socket, as
// /plans asks plan_list); both answer through plansvc.LiveOp. session is
// a /plans row's session: the gateway's plan id, or dund's session id.
//
//	GET  /plans/living?session=S              {items}
//	GET  /plans/living/item?session=S&key=K   one item
//	GET  /plans/living/file?session=S&key=K   an artifact's file
//	POST /plans/living/poke   {session, key}  run it now → the item (running)
//	GET  /plans/living/runs?session=S&key=K   {runs}: its history, newest first
//	GET  /plans/living/run?session=S&key=K&n=N  entry N's output
//	GET  /plans/living/script?session=S&key=K {key, field, command, file?, path?, text}
//	POST /plans/living/script {session, key, text}       edit it → the item
//	POST /plans/living/pause  {session, key, paused}      → the item
//	POST /plans/living/raw    {session, key, text, version} a raw artifact's file → the item; 409 when it changed since version

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// newLive is the gateway's host of its plans' watches and artifacts: the
// plans in its store, their session directories and folders, notices by
// the same routes as the plans' own.
func (h *taskHub) newLive() *plansvc.Live {
	return plansvc.NewLive(plansvc.LiveHost{
		Plan: func(id string) (*taskgraph.Graph, string, bool) {
			if _, err := os.Stat(h.planFile(id)); err != nil {
				return nil, "", false
			}
			d, err := h.store.Load(context.Background(), id)
			if err != nil {
				return nil, "", false
			}
			g := d.Graph.Clone()
			return &g, d.Preamble, true
		},
		Dir:    h.sessionDir,
		Folder: h.folder,
		Tell:   func(id string, n plansvc.Notice) { h.route(id, n) },
		Name:   h.noticePlan,
		SetField: func(ctx context.Context, id, key, field, value, by string) (bool, error) {
			return h.setLiveField(ctx, id, key, field, value, by)
		},
	})
}

// setLiveField edits an inline script in plan id: a step's through the
// plan's verbs (Route tells the owner), the plan's own in its notes.
func (h *taskHub) setLiveField(ctx context.Context, id, key, field, value, by string) (bool, error) {
	d, err := h.store.Load(ctx, id)
	if err != nil {
		return false, err
	}
	probe := d.Graph.Clone()
	pre, err := planfile.SetLivingField(&probe, d.Preamble, key, field, value)
	if err != nil {
		return false, err
	}
	if pre == d.Preamble { // a step's
		err := h.service(id).Plan(id, by).Edit(ctx, func(g *taskgraph.Graph) error {
			_, err := planfile.SetLivingField(g, d.Preamble, key, field, value)
			return err
		})
		return err == nil, err
	}
	err = h.service(id).Update(ctx, by, id, func(d *plansvc.Data) error {
		p, err := planfile.SetLivingField(&d.Graph, d.Preamble, key, field, value)
		d.Preamble = p
		return err
	})
	if err == nil && h.watch != nil {
		err = h.watch.Render(id)
	}
	return false, err
}

// hostsPlan: plan id is the gateway's own.
func (h *taskHub) hostsPlan(id string) bool {
	if !h.enabled() || id == "" {
		return false
	}
	_, err := os.Stat(h.planFile(id))
	return err == nil
}

// liveDo is one operation on session's plan's items: the gateway's own, or
// dund's.
func (s *Server) liveDo(ctx context.Context, q proto.PlanLive) (proto.PlanLived, error) {
	if s.tasks.hostsPlan(q.Session) {
		return plansvc.LiveOp(ctx, s.tasks.lives, q.Session, q)
	}
	sock := s.msg.dund()
	if sock == "" {
		return proto.PlanLived{}, errNoLivePlan
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ev, err := dundAsk(ctx, sock, &q)
	if err != nil {
		return proto.PlanLived{}, err
	}
	r, ok := ev.Payload.(*proto.PlanLived)
	if !ok {
		return proto.PlanLived{}, errors.New("dund answered plan_live with something else (an older dund?)")
	}
	return *r, nil
}

var errNoLivePlan = errors.New("no such plan on this host")

// liveCode is err's status: 404 a plan or item not there, 409 an edit
// from an older version, else 400.
func liveCode(err error) int {
	m := err.Error()
	switch {
	case errors.Is(err, plansvc.ErrNoItem), errors.Is(err, errNoLivePlan), strings.Contains(m, plansvc.ErrNoItem.Error()),
		strings.HasPrefix(m, "no such session"), strings.Contains(m, "no such plan"):
		return http.StatusNotFound
	case errors.Is(err, plansvc.ErrConflict), strings.Contains(m, plansvc.ErrConflict.Error()):
		return http.StatusConflict
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusBadGateway
	}
	return http.StatusBadRequest
}

// serveLive serves one of the routes above: op, read from the query (GET)
// or the body (POST).
func (s *Server) serveLive(op, method string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.gate(w, r); !ok {
			return
		}
		m := method
		if op == proto.LiveScript && r.Method == http.MethodPost {
			m, op = http.MethodPost, proto.LiveEditScript
		}
		if r.Method != m {
			w.Header().Set("Allow", m)
			http.Error(w, m, http.StatusMethodNotAllowed)
			return
		}
		q := proto.PlanLive{Op: op}
		if m == http.MethodGet {
			v := r.URL.Query()
			q.Session, q.Key = v.Get("session"), v.Get("key")
			q.N, _ = strconv.Atoi(v.Get("n"))
		} else {
			var b liveWriteArgs
			if json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&b) != nil {
				http.Error(w, "{session, key, …}", http.StatusBadRequest)
				return
			}
			q.Session, q.Key, q.Text, q.Version, q.Paused = b.Session, b.Key, b.Text, b.Version, b.Paused
		}
		got, e := s.liveAsk(r.Context(), q)
		if e != nil {
			e.write(w)
			return
		}
		if op == proto.LiveFile || op == proto.LiveRun {
			serveLiveBytes(w, got.Name, got.Data)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(got.JSON)
	}
}

// liveWriteArgs is a POST /plans/living/<op>'s body, and the mutations':
// poke's session and key, pause's paused, raw's text and version,
// script's text.
type liveWriteArgs struct {
	// Optional to gat: liveAsk refuses a missing one with the route's 400.
	Session string `json:"session" required:"false"`
	Key     string `json:"key" required:"false"`
	Text    string `json:"text,omitempty"`
	Version string `json:"version,omitempty"`
	Paused  bool   `json:"paused,omitempty"`
}

// liveAsk is one operation on session's plan's items, for a route or a
// mutation: session and key required (key but for the list), an error
// the route's status.
func (s *Server) liveAsk(ctx context.Context, q proto.PlanLive) (proto.PlanLived, *opErr) {
	if q.Session == "" || (q.Op != proto.LiveList && q.Key == "") {
		return proto.PlanLived{}, &opErr{http.StatusBadRequest, "session and key"}
	}
	got, err := s.liveDo(ctx, q)
	if err != nil {
		if liveCode(err) == http.StatusBadRequest {
			log.Printf("dun-acp: living %s %s %s: %v", q.Op, q.Session, q.Key, err)
		}
		return proto.PlanLived{}, &opErr{liveCode(err), err.Error()}
	}
	return got, nil
}

// liveItemDo is a write's answer: the item, as plansvc.LiveOp answers it.
func (s *Server) liveItemDo(ctx context.Context, op string, b liveWriteArgs) (plansvc.LiveItem, *opErr) {
	got, e := s.liveAsk(ctx, proto.PlanLive{Op: op, Session: b.Session, Key: b.Key, Text: b.Text, Version: b.Version, Paused: b.Paused})
	if e != nil {
		return plansvc.LiveItem{}, e
	}
	var it plansvc.LiveItem
	if err := json.Unmarshal(got.JSON, &it); err != nil {
		return plansvc.LiveItem{}, &opErr{http.StatusBadGateway, "the item's answer: " + err.Error()}
	}
	return it, nil
}

// serveLiveBytes writes a kept file: an image as its type, anything else
// as plain text; never run (a sandbox CSP, no sniffing).
func serveLiveBytes(w http.ResponseWriter, name string, b []byte) {
	ct := "text/plain; charset=utf-8"
	if plansvc.Format(name) == "image" {
		if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); t != "" {
			ct = t
		}
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

// liveRoutes registers the routes, each at /h/<host>/ too.
func (s *Server) liveRoutes() {
	s.hostRoute("/plans/living", s.serveLive(proto.LiveList, http.MethodGet))
	s.hostRoute("/plans/living/item", s.serveLive(proto.LiveItem, http.MethodGet))
	s.hostRoute("/plans/living/file", s.serveLive(proto.LiveFile, http.MethodGet))
	s.hostRoute("/plans/living/poke", s.serveLive(proto.LivePoke, http.MethodPost))
	s.hostRoute("/plans/living/runs", s.serveLive(proto.LiveRuns, http.MethodGet))
	s.hostRoute("/plans/living/run", s.serveLive(proto.LiveRun, http.MethodGet))
	s.hostRoute("/plans/living/script", s.serveLive(proto.LiveScript, http.MethodGet))
	s.hostRoute("/plans/living/pause", s.serveLive(proto.LivePause, http.MethodPost))
	s.hostRoute("/plans/living/raw", s.serveLive(proto.LiveRaw, http.MethodPost))
}
