package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/oauth"
	"github.com/iodesystems/dun/proto"
)

// The engine's half of dun↔dun messaging (dun/peers.go, proto/peer.go): a
// harness.PeerLink over the engine's own stdio. A request goes out as a
// peer_request event; dund answers with a peer_reply command, which the
// input reader hands back here by rid.

// underDund reports whether dund spawned this engine (internal/dund
// ExecSpawner sets DUN_DUND), and unsets it: a dun the agent runs in exec is
// not under dund, and must not think so.
func underDund() bool {
	on := os.Getenv("DUN_DUND") != ""
	_ = os.Unsetenv("DUN_DUND")
	return on
}

// peerTimeout bounds a wait for dund's reply. dund answers at once; a reply
// that does not come means dund is not there.
var peerTimeout = 15 * time.Second

type peerLink struct {
	em *emitter
	// link is the engine link (enginelink.go), nil over stdio: a request
	// open when a dund attaches goes again (resend).
	link *engineLink

	// ridBase makes request ids unique beyond this engine (pid and start):
	// dund remembers the mutating ones it did, so a request sent again
	// after its restart is answered, not done twice (internal/dund/peerdone.go).
	ridBase string

	mu      sync.Mutex
	seq     int
	waiting map[string]*peerCall
	// shares are the gateway grants held, by bearer (hello.shared).
	shares map[string]bool
}

type peerCall struct {
	req proto.PeerRequest
	ch  chan proto.PeerReply
}

func newPeerLink(em *emitter) *peerLink {
	return &peerLink{em: em, waiting: map[string]*peerCall{}, shares: map[string]bool{},
		ridBase: fmt.Sprintf("p%d.%d.", os.Getpid(), time.Now().UnixNano())}
}

// resend sends every open request again: a dund attached, and the one that
// had them may have gone without answering (docs/engine-adoption.md). dund
// does a mutating one (a message, a schedule change) once: a copy of one it
// did gets its first answer (internal/dund/peerdone.go). A reply to the
// first copy that comes after all is dropped (reply).
func (p *peerLink) resend() {
	p.mu.Lock()
	open := make([]proto.PeerRequest, 0, len(p.waiting))
	for _, c := range p.waiting {
		open = append(open, c.req)
	}
	p.mu.Unlock()
	for i := range open {
		p.em.emit(&open[i])
	}
}

// sharedCount is how many gateway grants are held.
func (p *peerLink) sharedCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.shares)
}

func (p *peerLink) call(ctx context.Context, req proto.PeerRequest) (proto.PeerReply, error) {
	return p.callFor(ctx, req, peerTimeout)
}

// msgTimeout bounds a message's delivery: dund starts a target whose engine
// is not running (dund deliver), which waits its turn behind others.
var msgTimeout = 2 * time.Minute

// oauthTimeout bounds an OAuth request to dund: one may wait on a person's
// login in a browser, which dund bounds at five minutes.
var oauthTimeout = 6 * time.Minute

// oauth asks dund for an OAuth server's token, or to log in or out
// (internal/oauth/oauthbroker.go).
func (p *peerLink) oauth(ctx context.Context, req oauth.Request) (oauth.Result, error) {
	rep, err := p.callFor(ctx, proto.PeerRequest{Op: "oauth", OAuth: &proto.OAuthReq{
		Op: req.Op, ID: req.ID, URL: req.URL, WWW: req.WWW, Rejected: req.Rejected, Spec: oauth.MarshalSpec(req.Spec)}}, oauthTimeout)
	var res oauth.Result
	if rep.OAuth != nil {
		res = oauth.Result{Authorization: rep.OAuth.Authorization, Revoked: rep.OAuth.Revoked,
			Status: oauth.UnmarshalStatus(rep.OAuth.Status)}
	}
	return res, err
}

// Share asks dund's MCP gateway for a shared server's endpoint
// (dun/gateway.go). The first share of a server waits on its start, which
// may wait on a login.
func (p *peerLink) Share(ctx context.Context, req harness.ShareRequest) (harness.ShareGrant, error) {
	b, err := json.Marshal(req)
	if err != nil {
		return harness.ShareGrant{}, err
	}
	rep, err := p.callFor(ctx, proto.PeerRequest{Op: "mcp_share", Share: &proto.McpShareReq{Request: string(b)}}, oauthTimeout)
	if err != nil {
		return harness.ShareGrant{}, err
	}
	if rep.Share == nil {
		return harness.ShareGrant{}, errors.New("dund gave no endpoint")
	}
	p.mu.Lock()
	p.shares[rep.Share.Bearer] = true
	p.mu.Unlock()
	return harness.ShareGrant{URL: rep.Share.URL, Bearer: rep.Share.Bearer, Key: rep.Share.Key}, nil
}

// Release gives a gateway client back.
func (p *peerLink) Release(ctx context.Context, bearer string) error {
	p.mu.Lock()
	delete(p.shares, bearer)
	p.mu.Unlock()
	_, err := p.call(ctx, proto.PeerRequest{Op: "mcp_release", Share: &proto.McpShareReq{Release: bearer}})
	return err
}

// loopStepDone is the harness's loop end (harness.SetLoopEnd): a plan loop
// bound to a step whose done-when passed at its join ends — the cancel
// goes to dund as a sched one. The join runs on the harness's goroutine
// and dund answers at once, but a dund that is not there must not hold
// the join: the cancel goes on its own goroutine. A loop dund does not
// hold any more (cancelled, or fired out since) is not an error: the
// binding is gone on the harness's side either way.
func (p *peerLink) loopStepDone(loop int, step string) {
	go func() {
		rep, err := p.sched(context.Background(), proto.SchedReq{Action: "cancel", ID: loop})
		if err != nil {
			return
		}
		if rep.Entry != nil {
			loop = rep.Entry.ID
		}
		p.em.emit(&proto.Notification{Kind: "schedule", Text: fmt.Sprintf("loop %d ended: step %s is done", loop, step)})
	}()
}

func (p *peerLink) callFor(ctx context.Context, req proto.PeerRequest, timeout time.Duration) (proto.PeerReply, error) {
	if onReader() { // its reply would wait behind this call (onreader.go)
		fmt.Fprintf(os.Stderr, "dun: %s asked of dund on the input reader: refused (a bug: the command must run off the reader)\n", req.Op)
		return proto.PeerReply{}, fmt.Errorf("%s: asked of dund on the engine's input reader, which reads dund's reply: refused, not waited on (a dun bug; report it)", req.Op)
	}
	ch := make(chan proto.PeerReply, 1)
	p.mu.Lock()
	p.seq++
	req.RID = p.ridBase + strconv.Itoa(p.seq)
	p.waiting[req.RID] = &peerCall{req: req, ch: ch}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.waiting, req.RID)
		p.mu.Unlock()
	}()
	p.em.emit(&req)
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case rep := <-ch:
		if rep.Error != "" {
			return rep, errors.New(rep.Error)
		}
		return rep, nil
	case <-t.C:
		if p.link != nil && !p.link.connected() {
			return proto.PeerReply{}, fmt.Errorf("dund did not answer within %s: dund is restarting (not attached); try again in a moment", timeout)
		}
		return proto.PeerReply{}, fmt.Errorf("dund did not answer within %s", timeout)
	case <-ctx.Done():
		return proto.PeerReply{}, ctx.Err()
	}
}

// replyLine is a peer_reply frame from dund (inputStream.setReplyFn).
func (p *peerLink) replyLine(line []byte) {
	var rep proto.PeerReply
	if json.Unmarshal(line, &rep) == nil {
		p.reply(rep)
	}
}

// reply hands dund's answer to the call waiting for it; a late one is
// dropped.
func (p *peerLink) reply(rep proto.PeerReply) {
	p.mu.Lock()
	c := p.waiting[rep.RID]
	// Taken: a second reply (to a resent copy) finds none.
	delete(p.waiting, rep.RID)
	p.mu.Unlock()
	if c != nil {
		c.ch <- rep
	}
}

func (p *peerLink) List(ctx context.Context) ([]harness.PeerSession, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "list"})
	if err != nil {
		return nil, err
	}
	out := make([]harness.PeerSession, 0, len(rep.Sessions))
	for _, s := range rep.Sessions {
		last, _ := time.Parse(time.RFC3339, s.LastActive)
		out = append(out, harness.PeerSession{ID: s.ID, Name: s.Name, Workspace: s.Workspace, Branch: s.Branch, Worktree: s.Worktree,
			State: s.State, Task: s.Task, Attached: s.Attached, You: s.You, LastActive: last, Shared: s.Shared, SpawnedBy: s.SpawnedBy})
	}
	return out, nil
}

func (p *peerLink) Send(ctx context.Context, agent int, to, text string, wake bool) (harness.PeerSent, error) {
	// ctx bounds it (msgWait): dund may start the target's engine first.
	rep, err := p.callFor(ctx, proto.PeerRequest{Op: "msg", To: to, Text: text, Wake: wake, Agent: agent}, msgTimeout)
	if err != nil {
		return harness.PeerSent{}, err
	}
	return harness.PeerSent{ID: rep.ID, Name: rep.Name, Busy: rep.Busy, Started: rep.Started, Queued: rep.Queued, Unwoken: rep.Unwoken}, nil
}

// peerIn routes the peer frames the input reader gets after Start:
// another session's message, dund's notices, a shared server's
// notification. dund's reply to this engine's request is not one of them:
// it goes to peerLink.replyLine from the link's creation (inputStream.replyFn).
func peerIn(h *harness.Harness, em *emitter) func(typ string, line []byte, item string) {
	return func(typ string, line []byte, item string) { // item: dund's work item (pull.go)
		switch typ {
		case "peer":
			var m proto.PeerMsg
			if json.Unmarshal(line, &m) != nil {
				return
			}
			// Every client shows it, dim, naming the sender; the model reads
			// it in its inbox, in dun's envelope (harness inbox.go).
			em.emit(&proto.Notification{Kind: "peer", Text: m.FromName + " (" + m.From + "): " + m.Text})
			if m.Human && m.Wake && wakeHold.Load() {
				wakePass.Store(true) // a person's message starts now, held or not
			}
			if m.Step != nil {
				h.StepReported(m.From, m.FromName, *m.Step, item) // a step's child's report: joined (harness stepchild.go)
				return
			}
			if m.Reverses != nil {
				h.DecisionReversed(m.From, m.FromName, *m.Reverses, item) // the person's reversal of this session's decision (harness decide.go)
				return
			}
			h.PeerMessageAs(m.From, m.FromName, m.Text, m.Wake, m.Human, item)
		case "service_notice":
			// dund about the service itself: an upgrade to wrap up for, or done.
			var n proto.ServiceNotice
			if json.Unmarshal(line, &n) == nil && strings.TrimSpace(n.Text) != "" {
				em.emit(&proto.Notification{Kind: "service", Text: n.Text})
				if !n.Quiet && wakeHold.Load() {
					wakePass.Store(true) // dund's one wake while held
				}
				h.Notice(n.Text, !n.Quiet, item)
			} else {
				h.CommitItems(item)
			}
		case "upgrade_hold":
			var u proto.UpgradeHold
			if json.Unmarshal(line, &u) == nil {
				setWakeHold(u.On, u.Gen)
			}
		case "mcp_notify":
			// A shared server's notification, from dund's gateway.
			var n proto.McpNotify
			if json.Unmarshal(line, &n) == nil {
				h.GatewayNotify(n.Key, n.Method, n.Params)
			}
		case "servers":
			// Another session wrote the global server file: re-read it now if
			// idle; a running turn's next one does at its start.
			// The clients get the new states quietly, as a server's activity
			// does: the splash and /mcp say the mode now.
			go func() {
				if h.FollowServersIfIdle(context.Background()) {
					em.emit(&proto.ServerEvent{Action: "activity", Servers: enginecmd.ServersProto(h.Servers()),
						Tools: h.ToolNames(), Background: true})
				}
			}()
		}
	}
}
