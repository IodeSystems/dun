package harness

import (
	"testing"
	"time"
)

// spendLedger is a ledger with an ask s (two sub-agents, one of them
// recorded the old way, under its own session id), an ask t in another
// currency, and rounds before and after the window [day, day+24h).
func spendLedger(t *testing.T) (*StatsLedger, time.Time) {
	t.Helper()
	l := NewStatsLedger(t.TempDir())
	day := time.Date(2026, 12, 23, 0, 0, 0, 0, time.Local)
	at := func(h int) time.Time { return day.Add(time.Duration(h) * time.Hour) }
	for _, r := range []RoundStat{
		{Time: at(-1), Session: "s", Prompt: 1, Completion: 1, Cost: 5, Currency: "USD", Costed: true}, // yesterday
		{Time: at(1), Session: "s", Prompt: 100, Completion: 10, Cost: 0.25, Currency: "USD", Costed: true},
		{Time: at(2), Session: "s", Child: "child#1", Prompt: 200, Completion: 20, Cost: 0.5, Currency: "USD", Costed: true},
		{Time: at(3), Session: "s", Child: "child#1", Prompt: 50, Completion: 5}, // uncosted
		{Time: at(4), Session: "s.2", Prompt: 300, Completion: 30, Cost: 1, Currency: "USD", Costed: true},
		{Time: at(5), Session: "t", Prompt: 10, Completion: 1, Cost: 2, Currency: "EUR", Costed: true},
		{Time: at(6), Session: "t", Child: "child#1", Prompt: 10, Completion: 1, Cost: 0.1, Currency: "USD", Costed: true},
		{Time: at(24), Session: "s", Prompt: 1, Completion: 1, Cost: 7, Currency: "USD", Costed: true}, // tomorrow: until is not in it
	} {
		if err := l.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	return l, day
}

func TestChatOfRoundFollowsTheLedgersParentLink(t *testing.T) {
	for _, c := range []struct {
		r          RoundStat
		chat, root string
	}{
		{RoundStat{Session: "s"}, "s", "s"},
		{RoundStat{Session: "s", Child: "child#3"}, "s.3", "s"},
		{RoundStat{Session: "s.2"}, "s.2", "s"},
		{RoundStat{Session: "s", Child: "child#1.2"}, "s.1.2", "s"},
		{RoundStat{}, "", ""},
	} {
		if chat, root := ChatOfRound(c.r); chat != c.chat || root != c.root {
			t.Errorf("%+v: %q under %q, want %q under %q", c.r, chat, root, c.chat, c.root)
		}
	}
}

// A chat's own spend, and its sub-chats' rolled up, in the window only.
func TestChatSpendRollsUpSubChatsInTheWindow(t *testing.T) {
	l, day := spendLedger(t)
	chat, chats := l.ChatSpend("s", day, day.Add(24*time.Hour))
	if chat.Own.Rounds != 1 || chat.Own.Cost != 0.25 || chat.Own.Currency != "USD" {
		t.Errorf("own: %+v", chat.Own)
	}
	if chat.All.Rounds != 4 || chat.All.Cost != 1.75 || chat.All.Costed != 3 || chat.All.Prompt != 650 {
		t.Errorf("rolled up: %+v", chat.All)
	}
	var got []string
	for _, c := range chats {
		got = append(got, c.Chat+"<"+c.Parent)
	}
	if len(got) != 3 || got[0] != "s<" || got[1] != "s.1<s" || got[2] != "s.2<s" {
		t.Errorf("breakdown: %v", got)
	}
	// The uncosted round is a round of the sub-chat's, its cost not guessed.
	if s1 := chats[1]; s1.Own.Rounds != 2 || s1.Own.Costed != 1 || s1.Own.Cost != 0.5 {
		t.Errorf("s.1: %+v", s1.Own)
	}
	// A sub-chat's own figure is its own; it has no sub-chats.
	sub, subs := l.ChatSpend("s.2", day, day.Add(24*time.Hour))
	if sub.Parent != "s" || sub.Own.Cost != 1 || sub.All.Cost != 1 || len(subs) != 1 {
		t.Errorf("s.2: %+v %v", sub, subs)
	}
	// All time: yesterday's and tomorrow's are in it.
	if all, _ := l.ChatSpend("s", time.Time{}, time.Time{}); all.All.Cost != 13.75 || all.All.Rounds != 6 {
		t.Errorf("all time: %+v", all.All)
	}
	// A window with nothing in it.
	if none, chats := l.ChatSpend("s", day.Add(-48*time.Hour), day.Add(-47*time.Hour)); none.All.Rounds != 0 || none.All.Costed != 0 || len(chats) != 0 {
		t.Errorf("empty window: %+v %v", none, chats)
	}
}

// The host's spend, by ask then chat; a currency never added to another.
func TestSpendByChatPartitionsAndKeepsCurrenciesApart(t *testing.T) {
	l, day := spendLedger(t)
	total, asks := l.SpendByChat(day, day.Add(24*time.Hour), nil)
	if total.Rounds != 6 || !total.Mixed || total.Costs["USD"] != 1.85 || total.Costs["EUR"] != 2 {
		t.Errorf("total: %+v", total)
	}
	if total.Since != day || !total.Until.Equal(day.Add(24*time.Hour)) {
		t.Errorf("window: %v %v", total.Since, total.Until)
	}
	if len(asks) != 2 || asks[0].Root != "t" || asks[1].Root != "s" {
		t.Fatalf("asks: %+v", asks)
	}
	tt := asks[0]
	if !tt.Total.Mixed || tt.Total.Currency != "EUR" || tt.Total.Cost != 2 || tt.Total.Costs["USD"] != 0.1 || tt.Total.Costs["EUR"] != 2 {
		t.Errorf("t: %+v", tt.Total)
	}
	if len(tt.Chats) != 2 || !tt.Chats[0].All.Mixed || tt.Chats[0].Own.Mixed || tt.Chats[1].Chat != "t.1" || tt.Chats[1].Own.Currency != "USD" {
		t.Errorf("t's chats: %+v", tt.Chats)
	}
	if s := asks[1]; s.Total.Cost != 1.75 || s.Total.Mixed || len(s.Chats) != 3 {
		t.Errorf("s: %+v", s)
	}
}

// Add folds figures as the rounds would have: currencies apart.
func TestUsageTotalsAddKeepsCurrenciesApart(t *testing.T) {
	var a UsageTotals
	a.Add(UsageTotals{Rounds: 2}) // uncosted: no cost
	if a.Costed != 0 || a.Currency != "" || a.Rounds != 2 {
		t.Errorf("uncosted: %+v", a)
	}
	a.Add(UsageTotals{Rounds: 1, Costed: 1, Cost: 1, Currency: "USD"})
	a.Add(UsageTotals{Rounds: 1, Costed: 1, Cost: 2, Currency: "USD"})
	if a.Cost != 3 || a.Mixed {
		t.Errorf("one currency: %+v", a)
	}
	a.Add(UsageTotals{Rounds: 2, Costed: 2, Cost: 1, Currency: "USD", Mixed: true, Costs: map[string]float64{"USD": 1, "EUR": 4}})
	if a.Cost != 4 || !a.Mixed || a.Costs["USD"] != 4 || a.Costs["EUR"] != 4 || a.Costed != 4 || a.Rounds != 6 {
		t.Errorf("mixed: %+v", a)
	}
}

// treeLedger: an ask a with a hosted sub-agent, a stream k it started in
// another folder (its own session, a root by its id) with a sub-agent of
// its own, a stream m that k started, and an ask z of no one's.
func treeLedger(t *testing.T) (*StatsLedger, time.Time) {
	t.Helper()
	l := NewStatsLedger(t.TempDir())
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, time.Local)
	at := func(h int) time.Time { return day.Add(time.Duration(h) * time.Hour) }
	for _, r := range []RoundStat{
		{Time: at(-2), Session: "a", Prompt: 1, Cost: 4, Currency: "USD", Costed: true}, // before the window
		{Time: at(1), Session: "a", Prompt: 10, Cost: 1, Currency: "USD", Costed: true},
		{Time: at(2), Session: "a", Child: "child#1", Prompt: 20, Cost: 0.5, Currency: "USD", Costed: true},
		{Time: at(3), Session: "k", Prompt: 30, Cost: 2, Currency: "USD", Costed: true},
		{Time: at(4), Session: "k", Child: "child#1", Prompt: 40, Cost: 0.25, Currency: "USD", Costed: true},
		{Time: at(5), Session: "m", Prompt: 50, Cost: 0.125, Currency: "USD", Costed: true},
		{Time: at(6), Session: "z", Prompt: 60, Cost: 3, Currency: "USD", Costed: true},
	} {
		if err := l.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	return l, day
}

func chatsOf(cs []SpendChat) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Chat+"<"+c.Parent)
	}
	return out
}

// A stream an ask started rolls up into the ask's spend through the
// host's tree, at read: the ask's total holds it, its own part stays its
// own, the stream is a chat under it and no ask of its own, and the
// stream's figure is its own and its sub-chats'.
func TestSpendRollsUpThroughTheTree(t *testing.T) {
	l, day := treeLedger(t)
	tree := SpendTree{"k": "a", "m": "k", "z": "you-nobody"}
	end := day.Add(24 * time.Hour)
	total, asks := l.SpendByChatIn(tree, day, end, nil)
	if total.Rounds != 6 || total.Cost != 6.875 {
		t.Errorf("total: %+v", total)
	}
	var roots []string
	for _, a := range asks {
		roots = append(roots, a.Root)
	}
	// z's parent is no chat with rounds: it is still the top of its tree,
	// under a root with no rounds in the window.
	if len(asks) != 2 || asks[0].Root != "a" || asks[1].Root != "you-nobody" {
		t.Fatalf("asks: %v", roots)
	}
	a := asks[0]
	if a.Total.Cost != 3.875 || a.Total.Rounds != 5 {
		t.Errorf("a: %+v", a.Total)
	}
	if got := chatsOf(a.Chats); len(got) != 5 || got[0] != "a<" || got[1] != "a.1<a" || got[2] != "k<a" || got[3] != "k.1<k" || got[4] != "m<k" {
		t.Errorf("a's chats: %v", got)
	}
	if k := a.Chats[2]; k.Own.Cost != 2 || k.All.Cost != 2.375 {
		t.Errorf("k: %+v", k)
	}
	if z := asks[1]; len(z.Chats) != 2 || z.Chats[0].Chat != "you-nobody" || z.Chats[0].Own.Rounds != 0 || z.Chats[0].All.Cost != 3 {
		t.Errorf("z: %+v", z)
	}

	chat, chats := l.ChatSpendIn(tree, "a", day, end)
	if chat.Own.Cost != 1 || chat.All.Cost != 3.875 || len(chats) != 5 {
		t.Errorf("a's chat: %+v %v", chat, chatsOf(chats))
	}
	chat, chats = l.ChatSpendIn(tree, "k", day, end)
	if chat.Parent != "a" || chat.Own.Cost != 2 || chat.All.Cost != 2.375 {
		t.Errorf("k's chat: %+v", chat)
	}
	if got := chatsOf(chats); len(got) != 3 || got[0] != "k<a" || got[1] != "k.1<k" || got[2] != "m<k" {
		t.Errorf("k's breakdown: %v", got)
	}
}

// Rollback, and an older reader: no tree reads as before, each stream an
// ask of its own; and SpendByChat and ChatSpend are the treeless reads.
func TestSpendWithNoTreeIsTodays(t *testing.T) {
	l, day := treeLedger(t)
	end := day.Add(24 * time.Hour)
	_, asks := l.SpendByChatIn(nil, day, end, nil)
	_, old := l.SpendByChat(day, end, nil)
	if len(asks) != 4 || len(old) != 4 {
		t.Fatalf("asks: %d, %d", len(asks), len(old))
	}
	for i := range asks {
		if asks[i].Root != old[i].Root || asks[i].Total.Cost != old[i].Total.Cost || len(asks[i].Chats) != len(old[i].Chats) {
			t.Errorf("ask %d: %+v, %+v", i, asks[i], old[i])
		}
	}
	if c, _ := l.ChatSpend("a", day, end); c.All.Cost != 1.5 || c.Own.Cost != 1 {
		t.Errorf("a: %+v", c)
	}
	if c, _ := l.ChatSpend("k", day, end); c.Parent != "" || c.All.Cost != 2.25 {
		t.Errorf("k: %+v", c)
	}
}

// A loop in the tree is refused: each chat on it reads as a root of its
// own, and every round is counted once; a link to itself is no link; a
// tree never moves a sub-agent off the parent its id names.
func TestSpendTreeRefusesALoop(t *testing.T) {
	l, day := treeLedger(t)
	end := day.Add(24 * time.Hour)
	total, asks := l.SpendByChatIn(SpendTree{"a": "k", "k": "a", "m": "m", "a.1": "z"}, day, end, nil)
	if total.Rounds != 6 {
		t.Errorf("total: %+v", total)
	}
	n := 0
	for _, a := range asks {
		n += a.Total.Rounds
		if a.Root == "a" && (len(a.Chats) != 2 || a.Chats[1].Chat != "a.1") {
			t.Errorf("a: %v", chatsOf(a.Chats))
		}
	}
	if n != 6 || len(asks) != 4 {
		t.Errorf("asks: %d rounds in %d asks", n, len(asks))
	}
	// A chain into a loop ends at the loop's chat, now a root.
	_, asks = l.SpendByChatIn(SpendTree{"m": "k", "k": "z2", "z2": "k"}, day, end, nil)
	for _, a := range asks {
		if a.Root == "k" && len(a.Chats) != 3 {
			t.Errorf("k: %v", chatsOf(a.Chats))
		}
	}
}
