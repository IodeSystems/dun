package acpgw

// GET /usage?kind=session&session=<id>
// GET /usage?kind=run&session=<id>&turn=<n>
// GET /usage?kind=period&since=<RFC3339>&until=<RFC3339>
// GET /usage?kind=chat&session=<id>[&since=<RFC3339>][&until=<RFC3339>]
// GET /usage?kind=spend[&since=<RFC3339>][&until=<RFC3339>]
//
// chat and spend are spend partitioned by chat (docs/product.md "Spend is
// partitioned by chat"; harness/spendwindow.go), in a window: no since is
// all time, no until no end. chat is one chat's: its own, with its
// sub-chats rolled up, and its breakdown by chat. spend is the host's:
// its total, by context (the folder the ask started in), then ask (a
// root session), then chat. Both read through the host's tree (spendTree):
// a stream an ask started in another folder, a plan owner, is a chat of
// that ask's, its spend in the ask's (docs/notes/stream-children.md,
// phase c); the ledger records no such link, and none is stored.
//
// The host's usage figures, read from the stats ledger (rounds-*.jsonl
// under $DUN_HOME/stats) the harness writes — the same ledger F8's
// reports read. A figure is only what the ledger reported: token counts
// and, for rounds that reported one, their cost in one currency. The
// route derives no figure of its own: no price from tokens, no cost for
// an uncosted round, no total across currencies.

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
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
	case "chat":
		session := q.Get("session")
		since, until, ok := usageWindow(w, q)
		if !ok {
			return
		}
		if session == "" {
			http.Error(w, "session is required", http.StatusBadRequest)
			return
		}
		chat, chats := l.ChatSpendIn(s.spendTree(r.Context()), session, since, until)
		writeJSON(w, http.StatusOK, chatSpend{Since: since, Until: until, SpendChat: chat, Chats: nonNil(chats)})
	case "spend":
		since, until, ok := usageWindow(w, q)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, s.hostSpend(l, s.spendTree(r.Context()), since, until))
	default:
		http.Error(w, "kind must be session, run, period, chat or spend", http.StatusBadRequest)
	}
}

// spendTree is the host's tree as spend reads it: each chat the gateway's
// model source puts under another (its parent, its spawner: a stream's
// starter, a plan owner's), by the model's ids, which are the ledger's for
// a dun session. The source as last put to the host's model, else read
// now (no dund: its first put not made). A chat under no one is not in it,
// so its spend is read by its id alone, as before.
func (s *Server) spendTree(ctx context.Context) harness.SpendTree {
	var in proto.ModelInput
	s.model.mu.Lock()
	last := s.model.lastPut
	s.model.mu.Unlock()
	if last == "" || json.Unmarshal([]byte(last), &in) != nil {
		in = s.modelSource(ctx)
	}
	tree := harness.SpendTree{}
	for _, ms := range in.Sessions {
		up := ms.Parent
		if up == "" && ms.SpawnedBy != proto.PlanOwnerOf {
			up = ms.SpawnedBy
		}
		if ms.ID != "" && up != "" {
			tree[ms.ID] = up
		}
	}
	return tree
}

// usageWindow is a query's window: since and until, each optional
// (RFC 3339), until after since. False: it answered 400.
func usageWindow(w http.ResponseWriter, q url.Values) (since, until time.Time, ok bool) {
	var err error
	if v := q.Get("since"); v != "" {
		if since, err = time.Parse(time.RFC3339, v); err != nil {
			http.Error(w, "since must be an RFC3339 time", http.StatusBadRequest)
			return since, until, false
		}
	}
	if v := q.Get("until"); v != "" {
		if until, err = time.Parse(time.RFC3339, v); err != nil || (!since.IsZero() && !until.After(since)) {
			http.Error(w, "until must be an RFC3339 time after since", http.StatusBadRequest)
			return since, until, false
		}
	}
	return since, until, true
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// chatSpend is /usage?kind=chat's answer: the chat's figures and its
// breakdown, the chat first.
type chatSpend struct {
	Since time.Time `json:"since,omitzero"`
	Until time.Time `json:"until,omitzero"`
	harness.SpendChat
	Chats []harness.SpendChat `json:"chats"`
}

// spendAsk is one ask in /usage?kind=spend: its root session's figures,
// with the agent that holds it and its title when this host's logs know
// them.
type spendAsk struct {
	harness.SpendAsk
	Agent string `json:"agent,omitempty"`
	Title string `json:"title,omitempty"`
}

// spendContext is one context's asks: the folder they started in, ""
// when no log here names the session's folder.
type spendContext struct {
	Context string              `json:"context"`
	Total   harness.UsageTotals `json:"total"`
	Asks    []spendAsk          `json:"asks"`
}

// hostSpend is /usage?kind=spend's answer.
type hostSpend struct {
	Since    time.Time           `json:"since,omitzero"`
	Until    time.Time           `json:"until,omitzero"`
	Total    harness.UsageTotals `json:"total"`
	Contexts []spendContext      `json:"contexts"`
}

func (s *Server) hostSpend(l *harness.StatsLedger, tree harness.SpendTree, since, until time.Time) hostSpend {
	total, asks := l.SpendByChatIn(tree, since, until, nil)
	heads := s.sessionHeads()
	ans := hostSpend{Since: since, Until: until, Total: total, Contexts: []spendContext{}}
	byCtx := map[string]int{}
	for _, a := range asks {
		h := heads[a.Root]
		i, ok := byCtx[h.cwd]
		if !ok {
			i = len(ans.Contexts)
			byCtx[h.cwd] = i
			ans.Contexts = append(ans.Contexts, spendContext{Context: h.cwd})
		}
		c := &ans.Contexts[i]
		c.Total.Add(a.Total)
		c.Asks = append(c.Asks, spendAsk{SpendAsk: a, Agent: h.agent, Title: h.title})
	}
	slices.SortStableFunc(ans.Contexts, func(x, y spendContext) int { return harness.MoreSpent(x.Total, y.Total) })
	return ans
}

// sessionHead is what a session's log header says: its agent, folder
// and title.
type sessionHead struct{ agent, cwd, title string }

// sessionHeads is every session this host has a log of, by its id and by
// its agent's id when a rebuild gave it another: the first line of each
// log only, so no session is left out for being old (loggedSessions
// stops at maxListed).
func (s *Server) sessionHeads() map[string]sessionHead {
	out := map[string]sessionHead{}
	if s.Home == "" {
		return out
	}
	for _, a := range s.agentList() {
		paths, _ := filepath.Glob(filepath.Join(s.Home, "logs", a.Name, "*.jsonl"))
		for _, p := range paths {
			h, ok := readLogHeader(p)
			if !ok {
				continue
			}
			sh := sessionHead{agent: a.Name, cwd: h.Cwd}
			if t, ok := s.titles.get(a.Name, h.SessionID); ok {
				sh.title = t.Title
			}
			for _, id := range []string{h.SessionID, h.AgentSessionID} {
				if _, seen := out[id]; id != "" && !seen {
					out[id] = sh
				}
			}
		}
	}
	return out
}

// readLogHeader is a log's first line, when it is a header.
func readLogHeader(path string) (logHeader, bool) {
	var h logHeader
	f, err := os.Open(path)
	if err != nil {
		return h, false
	}
	defer f.Close()
	line, _ := bufio.NewReaderSize(io.LimitReader(f, 1<<20), 64<<10).ReadBytes('\n')
	if json.Unmarshal(line, &h) != nil || h.Version != 1 || h.SessionID == "" {
		return h, false
	}
	return h, true
}
