package acpgw

// The host's isolation and its privileged steps (docs/dun-acp.md "Trust:
// the one elevation"): which user the gateway runs as, and on a host set
// up with a separate user, the trust runs that grant it folders, restart
// or remove its service, each approved by the person.
//
//	GET  /host/trust[?device=D] trustAnswer, a pending run's draft D's
//	POST /host/trust/ask      {"step", "arg", "device"}: the run, pending,
//	                          with its draft
//	POST /host/trust/approve  {"id", "canon", "sig", "device",
//	                          "fingerprint"}: once the system has the
//	                          approval by device (hosttrust.ApprovedIn),
//	                          the run's fingerprint as the desk showed it,
//	                          and its signature over the draft; the run
//	                          goes to root's drain
//	POST /host/trust/deny     {"id", "reason"}
//
// canon, sig and device (the approving device's Ed25519 key, one of the
// pinned: a run's grant names the key that signs it; absent, the first
// pinned) are base64 in JSON and in the query. The run views are
// hosttrust.RunView.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/user"

	"github.com/iodesystems/agentkit/trust"
	"github.com/iodesystems/dun/internal/hosttrust"
)

// Isolation is which user the gateway runs as.
type Isolation struct {
	// User is the account the gateway runs as.
	User string `json:"user"`
	// Separate: a user of its own (set up with trust), not the person's.
	Separate bool `json:"separate"`
	// Person is whose folders it is granted (separate only).
	Person string `json:"person,omitempty"`
	// Folders is how many folders it can reach (separate only).
	Folders int `json:"folders"`
}

// EnableTrust serves the host's trust runs: svc embeds the Authority,
// subject is this host's run approvals' subject (hosttrust.Subject).
func (s *Server) EnableTrust(svc *hosttrust.Service, subject string) {
	s.trust, s.trustSubject = svc, subject
}

func (s *Server) isolation() Isolation {
	var iso Isolation
	if u, err := user.Current(); err == nil {
		iso.User = u.Username
	}
	if s.trust != nil && s.trust.Setup.User == iso.User {
		iso.Separate = true
		iso.Person = s.trust.Setup.Person
		iso.Folders = len(hosttrust.ReadMachine(s.TrustRoot, s.trust.Setup.Unit).Folders)
	}
	return iso
}

// trustAnswer is GET /host/trust.
type trustAnswer struct {
	Isolation Isolation `json:"isolation"`
	// Trust is set up here: trust exec, its pin and this gateway's
	// Authority (false: a host running as its person's own user).
	Linked bool `json:"linked"`
	// HostKey: trust exec's own key is known (its claims are accepted).
	HostKey bool   `json:"hostKey"`
	Host    string `json:"host,omitempty"`
	Unit    string `json:"unit,omitempty"`
	// Subject is the system change a run's approval is (op set).
	Subject string `json:"subject,omitempty"`
	// Devices are the keys root runs are pinned to (base64 in JSON): the
	// devices that may approve them. Device is the first.
	Devices [][]byte `json:"devices,omitempty"`
	Device  []byte   `json:"device,omitempty"`
	// Split is the system's split key's id when root runs here are pinned
	// to it: each run's draft is then signed by its ceremony at the
	// primary host (a draft's split), and any device of the system approves.
	Split string `json:"split,omitempty"`
	// Steps are what the window offers, Scripts the shipped scripts and
	// their sha256.
	Steps   []string            `json:"steps"`
	Scripts []hosttrust.Script  `json:"scripts"`
	Machine hosttrust.Machine   `json:"machine"`
	Runs    []hosttrust.RunView `json:"runs"`
	// Signed is the host's signed items — product and release signatures
	// and profile grants (hosttrust.SignedView), newest first — which the
	// desk lists beside the run history.
	Signed []hosttrust.SignedView `json:"signed"`
	// Sandboxes is the sessions' sandboxes (sandbox.go): the
	// minimum, and the sessions running looser than it.
	Sandboxes sandboxesAnswer `json:"sandboxes"`
}

// queryDevice is ?device=, base64 (standard or URL-safe; nil when absent).
func queryDevice(r *http.Request) ([]byte, error) {
	return decodeDevice(r.URL.Query().Get("device"))
}

// decodeDevice is a device's key in base64, standard or URL-safe; nil
// for "".
func decodeDevice(q string) ([]byte, error) {
	if q == "" {
		return nil, nil
	}
	if b, err := base64.StdEncoding.DecodeString(q); err == nil {
		return b, nil
	}
	return base64.RawURLEncoding.DecodeString(q)
}

func (s *Server) trustState(ctx context.Context, device []byte) trustAnswer {
	a := trustAnswer{Isolation: s.isolation(), Steps: []string{}, Scripts: []hosttrust.Script{}, Runs: []hosttrust.RunView{}, Signed: []hosttrust.SignedView{}, Sandboxes: s.sandboxesState()}
	if s.trust == nil {
		a.Machine = hosttrust.Machine{Folders: []string{}, Hardening: []string{}}
		return a
	}
	st := s.trust.Setup
	a.Linked, a.HostKey, a.Host, a.Unit, a.Subject, a.Devices = true, st.HostKey != "", st.Host, st.Unit, s.trustSubject, st.Pinned()
	if len(a.Devices) > 0 {
		a.Device = a.Devices[0]
	}
	a.Split = s.trust.SplitKey()
	a.Steps = []string{"grant", "revoke", "restart", "remove-service", "remove-user"}
	for _, sc := range hosttrust.Scripts() {
		if sc.Run {
			a.Scripts = append(a.Scripts, sc)
		}
	}
	a.Machine = hosttrust.ReadMachine(s.TrustRoot, st.Unit)
	if runs, err := s.trust.Runs(ctx, device); err == nil {
		a.Runs = runs
	}
	if signed, err := s.trust.Signed(ctx); err == nil {
		a.Signed = signed
	}
	return a
}

func trustCode(err error) int {
	switch {
	case errors.Is(err, hosttrust.ErrNotApproved), errors.Is(err, hosttrust.ErrNotPinned), errors.Is(err, hosttrust.ErrFingerprint), errors.Is(err, trust.ErrNoKey), errors.Is(err, trust.ErrBadSignature), errors.Is(err, trust.ErrDraftStale), errors.Is(err, trust.ErrConflict):
		return http.StatusConflict
	case errors.Is(err, trust.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, trust.ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, trust.ErrTooMany):
		return http.StatusTooManyRequests
	}
	return http.StatusBadRequest
}

func (s *Server) serveTrust(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/host/trust" && r.Method == http.MethodGet {
		dev, err := queryDevice(r)
		if err != nil {
			http.Error(w, "device: a key in base64", http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, s.trustState(r.Context(), dev))
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "GET /host/trust; POST /host/trust/ask, /approve, /deny", http.StatusMethodNotAllowed)
		return
	}
	if s.trust == nil {
		noTrust.write(w)
		return
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	var body struct {
		Step        string `json:"step"`
		Arg         string `json:"arg"`
		ID          string `json:"id"`
		Canon       []byte `json:"canon"`
		Sig         []byte `json:"sig"`
		Reason      string `json:"reason"`
		Device      []byte `json:"device"`
		Fingerprint string `json:"fingerprint"`
	}
	if json.Unmarshal(b, &body) != nil {
		http.Error(w, "a JSON body", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	var v hosttrust.RunView
	var e *opErr
	switch r.URL.Path {
	case "/host/trust/ask":
		v, e = s.trustAsk(ctx, body.Step, body.Arg, body.Device)
	case "/host/trust/approve":
		v, e = s.trustApprove(ctx, body.ID, body.Canon, body.Sig, body.Device, body.Fingerprint)
	case "/host/trust/deny":
		v, e = s.trustDeny(ctx, body.ID, body.Reason)
	default:
		http.NotFound(w, r)
		return
	}
	if e != nil {
		e.write(w)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// noTrust is the 409 of a host with no trust.
var noTrust = &opErr{http.StatusConflict, "this host runs as its person's own user: no trust here (install it with install.sh --user dun)"}

// trustAsk is POST /host/trust/ask and the mutation askTrust: step's run,
// pending, with its draft for device (nil: the first pinned).
func (s *Server) trustAsk(ctx context.Context, step, arg string, device []byte) (hosttrust.RunView, *opErr) {
	if s.trust == nil {
		return hosttrust.RunView{}, noTrust
	}
	st, err := s.trust.StepFor(step, arg)
	if err != nil {
		return hosttrust.RunView{}, &opErr{http.StatusBadRequest, err.Error()}
	}
	v, err := s.trust.Ask(ctx, st, device)
	if err != nil {
		return hosttrust.RunView{}, &opErr{trustCode(err), err.Error()}
	}
	return v, nil
}

// trustApprove is POST /host/trust/approve and the mutation approveTrust:
// device's signature sig over the run's draft canon, taken by
// hosttrust.Service.Approve (the system's approval by that device, then
// trust's check of fingerprint, the desk's, and of the signature by its
// pinned key); then the run.
func (s *Server) trustApprove(ctx context.Context, id string, canon, sig, device []byte, fingerprint string) (hosttrust.RunView, *opErr) {
	if s.trust == nil {
		return hosttrust.RunView{}, noTrust
	}
	if err := s.trust.Approve(ctx, id, canon, sig, device, fingerprint, "the desk"); err != nil {
		return hosttrust.RunView{}, &opErr{trustCode(err), err.Error()}
	}
	v, _ := s.trust.Run(ctx, id, device)
	return v, nil
}

// trustDeny is POST /host/trust/deny and the mutation denyTrust.
func (s *Server) trustDeny(ctx context.Context, id, reason string) (hosttrust.RunView, *opErr) {
	if s.trust == nil {
		return hosttrust.RunView{}, noTrust
	}
	if err := s.trust.Deny(ctx, id, reason, "the desk"); err != nil {
		return hosttrust.RunView{}, &opErr{trustCode(err), err.Error()}
	}
	v, _ := s.trust.Run(ctx, id, nil)
	return v, nil
}

// noteTrust is the split key's push: {host, event} (keypart.Event), to
// the desks that asked for the pushes (as noteSessions).
const noteTrust = "_dunacp/trust"

// PushTrust sends ev to every desk that asked for the pushes (hub.go).
func (s *Server) PushTrust(ev any) {
	s.pushes.publish(topicTrust, notification(noteTrust, map[string]any{"host": s.Name, "event": ev}))
}
