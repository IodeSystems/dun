package acpgw

// GET /usage?kind=session&session=<id>
// GET /usage?kind=run&session=<id>&turn=<n>
// GET /usage?kind=period&since=<RFC3339>&until=<RFC3339>
//
// The host's usage figures, read from the stats ledger (rounds-*.jsonl
// under $DUN_HOME/stats) the harness writes — the same ledger F8's
// reports read. A figure is only what the ledger reported: token counts
// and, for rounds that reported one, their cost in one currency. The
// route derives no figure of its own: no price from tokens, no cost for
// an uncosted round, no total across currencies.

import (
	"net/http"
	"strconv"
	"time"

	"github.com/iodesystems/dun/internal/harness"
)

// usageStatsDir is where /usage reads the stats ledger: Server.UsageStatsDir
// when set (tests), else $DUN_HOME/stats.
func (s *Server) usageStatsDir() string {
	if s.UsageStatsDir != "" {
		return s.UsageStatsDir
	}
	return harness.DefaultStatsDir()
}

func (s *Server) serveUsage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	l := harness.NewStatsLedger(s.usageStatsDir())
	switch q.Get("kind") {
	case "session":
		session := q.Get("session")
		if session == "" {
			http.Error(w, "session is required", http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, l.SessionUsage(session))
	case "run":
		session := q.Get("session")
		turn, err := strconv.Atoi(q.Get("turn"))
		if session == "" || err != nil || turn < 1 {
			http.Error(w, "session and a turn of 1 or more are required", http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, l.RunUsage(session, turn))
	case "period":
		since, err := time.Parse(time.RFC3339, q.Get("since"))
		if err != nil {
			http.Error(w, "since (RFC3339) is required", http.StatusBadRequest)
			return
		}
		var until time.Time
		if v := q.Get("until"); v != "" {
			if until, err = time.Parse(time.RFC3339, v); err != nil || !until.After(since) {
				http.Error(w, "until must be an RFC3339 time after since", http.StatusBadRequest)
				return
			}
		}
		writeJSON(w, http.StatusOK, l.PeriodUsage(since, until))
	default:
		http.Error(w, "kind must be session, run or period", http.StatusBadRequest)
	}
}
