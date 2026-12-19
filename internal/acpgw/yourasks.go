package acpgw

// Your asks in the desk (docs/asks.md "Your questions and requests: the
// other direction"): the person's questions and requests to this host's
// dun sessions, as dund keeps them (proto.YourAsks on its socket, as /plans
// asks plan_list).
//
//	GET  /asks/yours                                   {items}: every item, open and archived
//	POST /asks/yours {op, item?, of?, words?, into?, note?, said?}  {items}: the ones changed
//
// Each item carries open: the session it was heard in as the desk opens it
// (planOpener). With no dund on the host the list is empty and an
// operation is refused.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/iodesystems/dun/proto"
)

// yourAskRow is an item as the desk reads it.
type yourAskRow struct {
	proto.YourAsk
	Open planSession `json:"open"`
}

func (s *Server) yourAsksRoutes() {
	s.hostRoute("/asks/yours", s.serveYourAsks)
}

// serveYourAsks serves GET and POST /asks/yours.
func (s *Server) serveYourAsks(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	var q proto.YourAsks
	switch r.Method {
	case http.MethodGet:
		q.Op = proto.YoursList
	case http.MethodPost:
		if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&q) != nil || q.Op == "" || q.Op == proto.YoursList {
			http.Error(w, "{op, item?, of?, words?, into?, note?, said?}", http.StatusBadRequest)
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
		return
	}
	sock := s.msg.dund()
	if sock == "" {
		if q.Op == proto.YoursList {
			writeJSON(w, http.StatusOK, map[string]any{"items": []yourAskRow{}})
			return
		}
		http.Error(w, "dund is not running on this host", http.StatusServiceUnavailable)
		return
	}
	// A reopen may start the session's engine to tell it.
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	ev, err := dundAsk(ctx, sock, &q)
	if err != nil {
		code := http.StatusBadRequest
		switch {
		case strings.HasPrefix(err.Error(), "no such item"):
			code = http.StatusNotFound
		case errors.Is(err, context.DeadlineExceeded):
			code = http.StatusBadGateway
		case q.Op == proto.YoursList: // an older dund: nothing to show
			writeJSON(w, http.StatusOK, map[string]any{"items": []yourAskRow{}})
			return
		}
		http.Error(w, err.Error(), code)
		return
	}
	d, ok := ev.Payload.(*proto.YourAsksDone)
	if !ok {
		if q.Op == proto.YoursList {
			writeJSON(w, http.StatusOK, map[string]any{"items": []yourAskRow{}})
			return
		}
		http.Error(w, "dund answered your_asks with something else (an older dund?)", http.StatusBadGateway)
		return
	}
	open := s.planOpener(r.Context())
	rows := make([]yourAskRow, 0, len(d.Items))
	for _, it := range d.Items {
		it.Owner = ""
		rows = append(rows, yourAskRow{YourAsk: it, Open: open(it.Session, it.Name, it.Workspace)})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": rows})
}
