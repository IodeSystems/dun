package harness

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Spend by chat, in a window (docs/product.md "Spend is partitioned by
// chat"): every chat is its own session, so what it spent is the model
// rounds recorded under it. A sub-agent's round is written by its root
// session's harness (children share its meter, roundstats.go), so the
// ledger's link from a sub-agent's round to its parent is the line's
// Session (the root) and Child ("child#N"): the round's chat is the
// sub-agent's session, <root>.<N> (childid.go). A line whose Session is
// itself a sub-agent's id is that chat, under its parent.
//
// A figure is only what the ledger reported, as UsageTotals is: no price
// from tokens, no cost for an uncosted round, no sum across currencies.

// ChatOfRound is the chat r was spent in and the root session (the ask)
// it is under: its session, or for a sub-agent's round the sub-agent's
// session. A round with no session (an in-memory one) is chat "" under
// root "".
func ChatOfRound(r RoundStat) (chat, root string) {
	chat, root = r.Session, r.Session
	if p, _, ok := ParseChildID(r.Session); ok {
		root = p
	}
	if n, ok := strings.CutPrefix(r.Child, "child#"); ok && n != "" && r.Session != "" {
		chat = r.Session + "." + n
	}
	return chat, root
}

// ChatParent is the chat c is a sub-chat of, "" for a root.
func ChatParent(c string) string {
	if i := strings.LastIndexByte(c, '.'); i > 0 {
		return c[:i]
	}
	return ""
}

// inChat says whether chat is c or one of its sub-chats.
func inChat(chat, c string) bool {
	return chat == c || strings.HasPrefix(chat, c+".")
}

// SpendChat is one chat's spend in a window: its own rounds', and with its
// sub-chats' rolled up (All; equal to Own for a chat with none).
type SpendChat struct {
	Chat   string      `json:"chat"`
	Parent string      `json:"parent,omitempty"`
	Own    UsageTotals `json:"own"`
	All    UsageTotals `json:"all"`
}

// SpendAsk is one root session's spend in a window: its total and its
// chats, the root first and each sub-chat after its parent.
type SpendAsk struct {
	Root  string      `json:"root"`
	Total UsageTotals `json:"total"`
	Chats []SpendChat `json:"chats"`
}

// SpendByChat is the spend in [since, until), by ask and chat: zero since
// is all time before until, zero until no end. keep, when not nil, picks
// the asks (root sessions) read. The asks come most spent first.
func (l *StatsLedger) SpendByChat(since, until time.Time, keep func(root string) bool) (total UsageTotals, asks []SpendAsk) {
	type acc struct {
		total UsageTotals
		own   map[string]*UsageTotals
		all   map[string]*UsageTotals
	}
	byRoot := map[string]*acc{}
	get := func(m map[string]*UsageTotals, k string) *UsageTotals {
		t := m[k]
		if t == nil {
			t = &UsageTotals{}
			m[k] = t
		}
		return t
	}
	l.eachRoundIn(since, until, func(r RoundStat) {
		chat, root := ChatOfRound(r)
		if keep != nil && !keep(root) {
			return
		}
		a := byRoot[root]
		if a == nil {
			a = &acc{own: map[string]*UsageTotals{}, all: map[string]*UsageTotals{}}
			byRoot[root] = a
		}
		addUsageTotals(&total, r)
		addUsageTotals(&a.total, r)
		addUsageTotals(get(a.own, chat), r)
		// The round counts in its chat and every chat above it, up to
		// the root: each is the same round, added once per figure.
		for c := chat; ; c = ChatParent(c) {
			addUsageTotals(get(a.all, c), r)
			if c == root || ChatParent(c) == "" {
				break
			}
		}
	})
	for root, a := range byRoot {
		ask := SpendAsk{Root: root, Total: a.total}
		for c, all := range a.all {
			sc := SpendChat{Chat: c, All: *all}
			if c != root {
				sc.Parent = ChatParent(c)
			}
			if own := a.own[c]; own != nil {
				sc.Own = *own
			}
			ask.Chats = append(ask.Chats, sc)
		}
		slices.SortFunc(ask.Chats, func(x, y SpendChat) int { return cmpChat(x.Chat, y.Chat) })
		asks = append(asks, ask)
	}
	slices.SortFunc(asks, func(x, y SpendAsk) int {
		return cmp.Or(MoreSpent(x.Total, y.Total), cmp.Compare(x.Root, y.Root))
	})
	total.Since, total.Until = since, until
	return total, asks
}

// ChatSpend is chat c's spend in [since, until): the chat with its own and
// rolled-up figures, and its breakdown, c first and each of its sub-chats
// after its parent. A chat with no round in the window has empty figures.
func (l *StatsLedger) ChatSpend(c string, since, until time.Time) (chat SpendChat, chats []SpendChat) {
	chat.Chat = c
	if c == "" {
		return chat, nil
	}
	root := c
	if i := strings.IndexByte(c, '.'); i > 0 {
		root = c[:i]
	}
	_, asks := l.SpendByChat(since, until, func(r string) bool { return r == root })
	for _, a := range asks {
		for _, sc := range a.Chats {
			if inChat(sc.Chat, c) {
				chats = append(chats, sc)
			}
		}
	}
	if len(chats) > 0 && chats[0].Chat == c {
		chat = chats[0]
	}
	chat.Parent = ChatParent(c)
	for i := range chats {
		if chats[i].Chat == c {
			chats[i].Parent = chat.Parent
		}
	}
	return chat, chats
}

// MoreSpent orders figures most spent first: the costed before the
// uncosted, then by cost, then by rounds. Costs in different currencies
// are not compared: the figure in the earlier-sorting currency comes first.
func MoreSpent(x, y UsageTotals) int {
	if (x.Costed > 0) != (y.Costed > 0) {
		if x.Costed > 0 {
			return -1
		}
		return 1
	}
	if x.Costed > 0 {
		if x.Currency != y.Currency {
			return cmp.Compare(x.Currency, y.Currency)
		}
		if c := cmp.Compare(y.Cost, x.Cost); c != 0 {
			return c
		}
	}
	return cmp.Compare(y.Rounds, x.Rounds)
}

// cmpChat orders a tree's chats: a parent before its sub-chats, sub-chats
// by number.
func cmpChat(x, y string) int {
	xs, ys := strings.Split(x, "."), strings.Split(y, ".")
	for i := 0; i < len(xs) && i < len(ys); i++ {
		if xs[i] == ys[i] {
			continue
		}
		if len(xs[i]) != len(ys[i]) && strings.Trim(xs[i], "0123456789") == "" && strings.Trim(ys[i], "0123456789") == "" {
			return cmp.Compare(len(xs[i]), len(ys[i]))
		}
		return cmp.Compare(xs[i], ys[i])
	}
	return cmp.Compare(len(xs), len(ys))
}

// eachRoundIn calls fn on every round in [since, until) (zero: no bound),
// skipping the month files wholly before since or from until on.
func (l *StatsLedger) eachRoundIn(since, until time.Time, fn func(RoundStat)) {
	if l == nil {
		return
	}
	paths, _ := filepath.Glob(filepath.Join(l.dir, "rounds-*.jsonl"))
	slices.Sort(paths)
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, path := range paths {
		mo, err := time.Parse("2006-01", strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "rounds-"), ".jsonl"))
		if err == nil && ((!since.IsZero() && !mo.AddDate(0, 1, 0).After(since)) || (!until.IsZero() && !mo.Before(until))) {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			var r RoundStat
			if line == "" || json.Unmarshal([]byte(line), &r) != nil || r.Kind != "" {
				continue
			}
			if (!since.IsZero() && r.Time.Before(since)) || (!until.IsZero() && !r.Time.Before(until)) {
				continue
			}
			fn(r)
		}
	}
}
