package acp

import (
	"context"
	"testing"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/proto"
)

func usageEvent(active int, cost float64, cur string) *proto.Usage {
	u := &proto.Usage{Active: active, Spend: &proto.Spend{Currency: cur, Session: &cost},
		TurnStats: &proto.TurnStats{Rounds: 2, Prompt: 1500, Cached: 1000, CacheWrite: 50, Completion: 200}}
	u.Window.Window = 32000
	return u
}

func usageUpdates(us []sdk.SessionUpdate) (out []*sdk.SessionUsageUpdate) {
	for _, u := range us {
		if u.UsageUpdate != nil {
			out = append(out, u.UsageUpdate)
		}
	}
	return
}

// A turn's usage event becomes a usage_update (window, context, cumulative
// dollar cost) and the prompt response's usage (the turn's totals); a round
// finishing mid-turn moves the context.
func TestUsage(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	<-r.d.creates
	r.ed.take()
	done := make(chan sdk.PromptResponse, 1)
	go func() {
		res, err := r.cc.Prompt(context.Background(), sdk.PromptRequest{SessionId: sid, Prompt: []sdk.ContentBlock{sdk.TextBlock("hi")}})
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "hi"}, &proto.Turn{Kind: "user"},
		&proto.Request{Phase: "done", Prompt: 900, Gen: 100, Window: 32000},
		usageEvent(2100, 0.25, "USD"), &proto.Done{})
	res := <-done
	if res.StopReason != sdk.StopReasonEndTurn || res.Usage == nil {
		t.Fatalf("response %+v", res)
	}
	u := res.Usage
	if u.InputTokens != 1500 || u.OutputTokens != 200 || u.TotalTokens != 1700 ||
		u.CachedReadTokens == nil || *u.CachedReadTokens != 1000 || u.CachedWriteTokens == nil || *u.CachedWriteTokens != 50 {
		t.Errorf("usage %+v", u)
	}
	ups := usageUpdates(r.ed.take())
	if len(ups) != 2 || ups[0].Used != 1000 || ups[0].Size != 32000 || ups[0].Cost != nil {
		t.Fatalf("round update: %+v", ups)
	}
	if ups[1].Used != 2100 || ups[1].Cost == nil || ups[1].Cost.Amount != 0.25 || ups[1].Cost.Currency != "USD" {
		t.Errorf("turn update: %+v", ups[1])
	}
}

// A cost not in dollars is left out; so is the turn's usage when dun gave
// no turn stats.
// The turn's own totals ride its usage_update as _meta.dun.turn, keyed
// by the turn; a round finishing before the turn ends carries none.
func TestUsageTurnMeta(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	<-r.d.creates
	r.ed.take()
	done := make(chan sdk.PromptResponse, 1)
	go func() {
		res, _ := r.cc.Prompt(context.Background(), sdk.PromptRequest{SessionId: sid, Prompt: []sdk.ContentBlock{sdk.TextBlock("hi")}})
		done <- res
	}()
	r.d.next()
	u := usageEvent(2100, 0.25, "USD")
	u.TurnStats.Turn = 3
	u.TurnStats.Cost, u.TurnStats.Currency, u.TurnStats.Costed = 0.25, "USD", 2
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "hi"}, &proto.Turn{Kind: "user"},
		&proto.Request{Phase: "done", Prompt: 900, Gen: 100, Window: 32000},
		u, &proto.Done{})
	<-done
	ups := usageUpdates(r.ed.take())
	if len(ups) != 2 || ups[0].Meta != nil {
		t.Fatalf("mid-turn update should carry no turn: %+v", ups)
	}
	if got := string(ups[1].Meta["dun"]); got != `{"turn":{"turn":3,"prompt":1500,"cached":1000,"cache_write":50,"completion":200,"cost":0.25,"cur":"USD","costed":2}}` {
		t.Fatalf("turn meta %s", got)
	}
}

func TestUsageNoCost(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	<-r.d.creates
	r.ed.take()
	done := make(chan sdk.PromptResponse, 1)
	go func() {
		res, _ := r.cc.Prompt(context.Background(), sdk.PromptRequest{SessionId: sid, Prompt: []sdk.ContentBlock{sdk.TextBlock("hi")}})
		done <- res
	}()
	r.d.next()
	u := usageEvent(500, 3, "credits")
	u.TurnStats = nil
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "hi"}, &proto.Turn{Kind: "user"}, u, &proto.Done{})
	if res := <-done; res.Usage != nil {
		t.Errorf("usage %+v", res.Usage)
	}
	if ups := usageUpdates(r.ed.take()); len(ups) != 1 || ups[0].Cost != nil || ups[0].Used != 500 {
		t.Errorf("updates %+v", ups)
	}
}

// "USD estimate" is sent as USD, marked in _meta.
func TestUsageEstimate(t *testing.T) {
	c := 0.5
	got := usageCost(&proto.Spend{Currency: llm.CurrencyUSDEstimate, Session: &c})
	if got == nil || got.Amount != 0.5 || got.Currency != "USD" || string(got.Meta["estimate"]) != "true" {
		t.Errorf("cost %+v", got)
	}
	if got := usageCost(&proto.Spend{Currency: llm.CurrencyUSD, Session: &c}); got == nil || got.Meta != nil {
		t.Errorf("exact cost %+v", got)
	}
}

// session/load sends one usage_update with the session's last usage.
func TestUsageLoad(t *testing.T) {
	r := newRig(t)
	r.d.state = []any{usageEvent(4000, 1.5, "USD")}
	if _, err := r.cc.LoadSession(context.Background(), sdk.LoadSessionRequest{SessionId: "s1", Cwd: r.cwd, McpServers: []sdk.McpServer{}}); err != nil {
		t.Fatal(err)
	}
	ups := usageUpdates(r.ed.take())
	if len(ups) != 1 || ups[0].Used != 4000 || ups[0].Size != 32000 || ups[0].Cost == nil || ups[0].Cost.Amount != 1.5 {
		t.Fatalf("updates %+v", ups)
	}
}

func TestAddUsageSumsHeldTurns(t *testing.T) {
	two := int64(2)
	a := &sdk.Usage{InputTokens: 10, OutputTokens: 1, TotalTokens: 11, CachedReadTokens: &two}
	b := &sdk.Usage{InputTokens: 20, OutputTokens: 2, TotalTokens: 22}
	got := addUsage(a, b)
	if got.InputTokens != 30 || got.OutputTokens != 3 || got.TotalTokens != 33 || got.CachedReadTokens == nil || *got.CachedReadTokens != 2 || got.CachedWriteTokens != nil {
		t.Fatalf("addUsage = %+v", got)
	}
	if addUsage(nil, b) != b || addUsage(a, nil) != a {
		t.Fatal("nil side should return the other")
	}
}

// Two rounds in one prompt: each round's spend event moves the cost before
// the prompt response (the second round's own update still shows the first
// cost until its spend lands), and the turn's usage event adds no new total.
func TestUsageCostPerRound(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	<-r.d.creates
	r.ed.take()
	done := make(chan sdk.PromptResponse, 1)
	go func() {
		res, _ := r.cc.Prompt(context.Background(), sdk.PromptRequest{SessionId: sid, Prompt: []sdk.ContentBlock{sdk.TextBlock("hi")}})
		done <- res
	}()
	r.d.next()
	spend := func(c float64) *proto.Spend { return &proto.Spend{Currency: "USD", Session: &c} }
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "hi"}, &proto.Turn{Kind: "user"},
		&proto.Request{Phase: "done", Prompt: 900, Gen: 100, Window: 32000}, spend(0.1),
		&proto.Request{Phase: "done", Prompt: 1500, Gen: 100, Window: 32000}, spend(0.25),
		usageEvent(1600, 0.25, "USD"), &proto.Done{})
	<-done
	ups := usageUpdates(r.ed.take())
	var costs []float64
	for _, u := range ups {
		if u.Cost != nil && (len(costs) == 0 || costs[len(costs)-1] != u.Cost.Amount) {
			costs = append(costs, u.Cost.Amount)
		}
	}
	if len(costs) != 2 || costs[0] != 0.1 || costs[1] != 0.25 {
		t.Fatalf("costs %v from %+v", costs, ups)
	}
	if last := ups[len(ups)-1]; last.Used != 1600 || last.Cost.Amount != 0.25 {
		t.Errorf("last %+v", last)
	}
}

// What the gateway said answered a turn, when it is not the model asked
// for, rides each usage_update as _meta.dun.answeredBy while it holds; a
// turn answered as asked drops it. session/load carries it too.
func TestUsageAnsweredBy(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	<-r.d.creates
	r.ed.take()
	turn := func(answered string, active int) {
		done := make(chan struct{})
		go func() {
			_, _ = r.cc.Prompt(context.Background(), sdk.PromptRequest{SessionId: sid, Prompt: []sdk.ContentBlock{sdk.TextBlock("hi")}})
			close(done)
		}()
		r.d.next()
		u := usageEvent(active, 0.25, "USD")
		u.TurnStats.AnsweredBy = answered
		r.d.emit(&proto.UserEcho{ID: "m1", Content: "hi"}, &proto.Turn{Kind: "user"}, u, &proto.Done{})
		<-done
	}
	turn("local-qwen4-35b-a3b", 2100)
	ups := usageUpdates(r.ed.take())
	if len(ups) != 1 || string(ups[0].Meta["dun"]) != `{"answeredBy":"local-qwen4-35b-a3b"}` {
		t.Fatalf("updates %+v", ups)
	}
	turn("", 2100) // same context and cost: sent for the change alone
	ups = usageUpdates(r.ed.take())
	if len(ups) != 1 || ups[0].Meta != nil {
		t.Fatalf("answered as asked: %+v", ups)
	}

	r2 := newRig(t)
	u := usageEvent(4000, 1.5, "USD")
	u.TurnStats.AnsweredBy = "local-qwen4-35b-a3b"
	r2.d.state = []any{u}
	if _, err := r2.cc.LoadSession(context.Background(), sdk.LoadSessionRequest{SessionId: "s1", Cwd: r2.cwd, McpServers: []sdk.McpServer{}}); err != nil {
		t.Fatal(err)
	}
	if ups := usageUpdates(r2.ed.take()); len(ups) != 1 || string(ups[0].Meta["dun"]) != `{"answeredBy":"local-qwen4-35b-a3b"}` {
		t.Fatalf("load: %+v", ups)
	}
}
