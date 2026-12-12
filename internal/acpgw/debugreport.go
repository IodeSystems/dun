package acpgw

// The desk's bug reports and error logs on a gateway (internal/bugreport;
// docs/dun-acp.md "Bug reports and error logs"): /debug/info, /debug/report
// and /debug/error, served for the gateway's own desk. Who reported is the
// gateway's login: a signed-in email, else the token's holder. With no
// tracker configured (the default) /debug/info says so and the desk offers
// Copy report and Download only.

import (
	"net/http"

	"github.com/iodesystems/dun/internal/bugreport"
)

func (s *Server) newReports() *bugreport.Handler {
	return &bugreport.Handler{
		Identify: s.identifyReport,
		Secrets:  func() []string { return []string{s.Token} },
		Logf:     s.Logf,
	}
}

// SetReporter sets the tracker reports go to (nil: none).
func (s *Server) SetReporter(sink bugreport.Sink) {
	s.reports.Sink = sink
	s.reports.Version = s.Version
}

func (s *Server) identifyReport(r *http.Request, _ []byte, _ *bugreport.Auth) (bugreport.Reporter, error) {
	if !s.originOK(r) {
		return bugreport.Reporter{}, &bugreport.Refused{Status: http.StatusForbidden, Msg: "origin not allowed"}
	}
	if ok, _ := s.authorized(r); !ok {
		return bugreport.Reporter{}, &bugreport.Refused{Status: http.StatusUnauthorized, Msg: "a token is required"}
	}
	who := bugreport.Reporter{System: "gateway " + s.Name, Device: "the gateway's token", Verified: "the gateway's login (its token)"}
	if sess, ok := s.sessionOf(r); ok {
		who.Device = sess.Email
		who.Verified = "the gateway's sign-in"
		who.User = &bugreport.User{ID: sess.Email, Email: sess.Email}
	}
	return who, nil
}
