package acpgw

// The ops beside the model (docs/notes/api-stack.md increment e;
// docs/dun-acp.md "The mutations and the reads"): queries for the reads
// the model will not hold (usage, setup, updates, downstream) and
// mutations for the write routes and the session-admin ACP methods that
// do not read the calling connection. Each op calls the function its old
// route or method calls; the old entry is served as before.
//
// A query takes arguments (query parameters, as model); a mutation takes
// one argument, body: the old route's JSON body, or the ACP method's
// params, field for field. An error is the old route's status
// (extensions.status); the ACP method's answer is unchanged.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/hosttrust"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/gwag/v2/gw/gat"
)

// register registers op id (a GET is a query, a POST a mutation), served
// in setup mode only when inSetup.
func register[I, O any](api huma.API, g *gat.Gateway, id, method, summary string, inSetup bool, h func(context.Context, *I) (*O, error)) {
	op := huma.Operation{OperationID: id, Method: method, Path: "/" + id, Summary: summary}
	if inSetup {
		op.Metadata = map[string]any{apiServedInSetup: true}
	}
	gat.Register(api, g, op, h)
}

// out is an op's answer.
type out[T any] struct {
	Body T
}

func answer[T any](v T, e *opErr) (*out[T], error) {
	if e != nil {
		return nil, e.op()
	}
	return &out[T]{Body: v}, nil
}

func (s *Server) registerOps(api huma.API, g *gat.Gateway) {
	get, post := http.MethodGet, http.MethodPost

	// Usage (GET /usage?kind=…), one query per kind.
	register(api, g, "usageSession", get, "A session's tokens and cost (GET /usage?kind=session).", false,
		func(ctx context.Context, in *struct {
			Session string `query:"session" required:"true"`
		}) (*out[harness.UsageTotals], error) {
			return answer(s.usageSession(in.Session))
		})
	register(api, g, "usageRun", get, "One turn's tokens and cost (GET /usage?kind=run).", false,
		func(ctx context.Context, in *struct {
			Session string `query:"session" required:"true"`
			Turn    int    `query:"turn" required:"true" doc:"1 or more."`
		}) (*out[harness.UsageTotals], error) {
			return answer(s.usageRun(in.Session, in.Turn))
		})
	register(api, g, "usagePeriod", get, "A period's tokens and cost (GET /usage?kind=period).", false,
		func(ctx context.Context, in *struct {
			Since string `query:"since" required:"true" doc:"RFC 3339."`
			Until string `query:"until" doc:"RFC 3339, after since; none: no end."`
		}) (*out[harness.UsageTotals], error) {
			return answer(s.usagePeriod(in.Since, in.Until))
		})
	register(api, g, "usageChat", get, "A chat's spend in a window and its breakdown, the chat first (GET /usage?kind=chat).", false,
		func(ctx context.Context, in *struct {
			Session string `query:"session" required:"true"`
			Since   string `query:"since" doc:"RFC 3339; none: all time."`
			Until   string `query:"until" doc:"RFC 3339, after since; none: no end."`
		}) (*out[chatSpend], error) {
			return answer(s.usageChat(ctx, in.Session, in.Since, in.Until))
		})
	register(api, g, "usageSpend", get, "The host's spend in a window: by context, ask and chat (GET /usage?kind=spend).", false,
		func(ctx context.Context, in *struct {
			Since string `query:"since" doc:"RFC 3339; none: all time."`
			Until string `query:"until" doc:"RFC 3339, after since; none: no end."`
		}) (*out[hostSpend], error) {
			return answer(s.usageSpend(ctx, in.Since, in.Until))
		})

	// Setup mode (GET and POST /setup): served in setup mode, as /setup.
	register(api, g, "setup", get, "Setup mode's status (GET /setup); with wait, after it changes from have, or in 50 s.", true,
		func(ctx context.Context, in *struct {
			Wait bool   `query:"wait" doc:"Wait for a change from have."`
			Have string `query:"have" doc:"The key of the status the desk has."`
		}) (*out[DundStatus], error) {
			st, e := s.setupLook(ctx, in.Wait, in.Have)
			return answerSetup(ctx, st, e)
		})
	register(api, g, "startSetup", post, "Set up (POST /setup): then setup mode's status.", true,
		func(ctx context.Context, _ *struct{}) (*out[DundStatus], error) {
			st, e := s.setupStart(ctx)
			return answerSetup(ctx, st, e)
		})

	// Updates (GET /updates, POST /updates/<act>): served in setup mode,
	// as their routes (an update is a way out of it).
	register(api, g, "updates", get, "What may be updated on this host (GET /updates).", true,
		func(ctx context.Context, _ *struct{}) (*out[UpdatesAnswer], error) {
			ans, on := s.updatesAnswer(ctx)
			if !on {
				return nil, huma.Error404NotFound("update checks are off on this gateway")
			}
			return &out[UpdatesAnswer]{Body: ans}, nil
		})
	for _, u := range []struct{ id, act, summary string }{
		{"checkUpdates", "check", "Check for updates now (POST /updates/check)."},
		{"runUpdate", "run", "Update install body.id now (POST /updates/run)."},
		{"setUpdateChannel", "channel", "Install body.id follows body.channel (POST /updates/channel)."},
		{"setUpdateAuto", "auto", "A release dun's update automatically, body.on (POST /updates/auto)."},
		{"updateSelf", "self", "Start dun-acp's own update (POST /updates/self)."},
		{"rollbackSelf", "rollback", "Put dun-acp's previous build back and restart it (POST /updates/rollback)."},
	} {
		register(api, g, u.id, post, u.summary, true,
			func(ctx context.Context, in *struct{ Body *updateAct }) (*out[UpdatesAnswer], error) {
				var b updateAct
				if in.Body != nil {
					b = *in.Body
				}
				return answer(s.updatesDo(ctx, u.act, b))
			})
	}

	// The write routes.
	register(api, g, "renameSession", post, "The person's rename of a session (POST /sessions/rename).", false,
		func(ctx context.Context, in *struct{ Body renameArgs }) (*out[renamed], error) {
			t, e := s.renameSession(in.Body)
			return answer(renamed{t}, e)
		})
	register(api, g, "cleanupSessions", post, "Remove the empty sessions' logs (POST /sessions/cleanup).", false,
		func(ctx context.Context, _ *struct{}) (*out[removed], error) {
			return answer(removed{s.cleanupSessions()}, nil)
		})
	register(api, g, "answerPlan", post, "Answer an ask (POST /plans/answer).", false,
		func(ctx context.Context, in *struct{ Body planAnswer }) (*out[planSent], error) {
			b := in.Body
			var result json.RawMessage
			if b.Result != nil {
				result, _ = json.Marshal(b.Result) // a value gat decoded from JSON marshals
			}
			sent, e := s.answerPlan(ctx, liveAnswer{PlanAnswer: proto.PlanAnswer{ID: b.ID, Choice: b.Choice, Pick: b.Pick, Approve: b.Approve,
				Note: b.Note, Reject: b.Reject, Ask: b.Ask, Version: b.Version, DocHash: b.DocHash}, Result: result, Items: b.Items, Report: b.Report})
			return answer(planSent{sent}, e)
		})
	register(api, g, "withdrawPlan", post, "Withdraw the person's pending proposal (POST /plans/withdraw).", false,
		func(ctx context.Context, in *struct{ Body proto.ProposalWithdraw }) (*out[planSent], error) {
			sent, e := s.withdrawPlan(ctx, in.Body)
			return answer(planSent{sent}, e)
		})
	register(api, g, "reverseDecision", post, "Reverse a decision made for the person (POST /plans/reverse): their words go to the deciding session.", false,
		func(ctx context.Context, in *struct{ Body proto.DecisionReverse }) (*out[planSent], error) {
			sent, e := s.reverseDecision(ctx, in.Body)
			return answer(planSent{sent}, e)
		})
	register(api, g, "discussReview", post, "A review's discussion, started unless start is false (POST /reviews/discuss).", false,
		func(ctx context.Context, in *struct {
			Body struct {
				ID    string `json:"id"`
				Start *bool  `json:"start,omitempty"`
			}
		}) (*out[reviewDiscussion], error) {
			return answer(s.discussDo(ctx, in.Body.ID, in.Body.Start))
		})

	// The session-admin ACP methods (/a/<agent>/acp _dunacp/session/*,
	// _dunacp/loop/stop): body is the method's params and its agent.
	register(api, g, "downstream", get, "What runs downstream of a session (_dunacp/session/downstream).", false,
		func(ctx context.Context, in *struct {
			Agent     string `query:"agent" required:"true"`
			SessionID string `query:"sessionId" required:"true"`
		}) (*out[downstream], error) {
			a, e := s.sessionAgent(in.Agent, in.SessionID)
			if e != nil {
				return nil, e.op()
			}
			return answer(s.sessionDownstream(a, in.SessionID), nil)
		})
	register(api, g, "archiveSession", post, "Close a session with a reason (_dunacp/session/archive).", false,
		func(ctx context.Context, in *struct{ Body sessionArchive }) (*out[archiveAnswer], error) {
			a, e := s.sessionAgent(in.Body.Agent, in.Body.SessionID)
			if e != nil {
				return nil, e.op()
			}
			b := in.Body
			return answer(s.archiveDo(a, b.SessionID, archiveArgs{Reason: b.Reason, Note: b.Note, Review: b.Review, Title: b.Title, Cwd: b.Cwd}))
		})
	register(api, g, "unarchiveSession", post, "Clear a session's archive (_dunacp/session/unarchive).", false,
		func(ctx context.Context, in *struct{ Body sessionRef }) (*out[unarchived], error) {
			a, e := s.sessionAgent(in.Body.Agent, in.Body.SessionID)
			if e != nil {
				return nil, e.op()
			}
			return answer(unarchived{s.marks.unarchive(a.Name, in.Body.SessionID)}, nil)
		})
	register(api, g, "deleteSession", post, "Delete a session from the gateway's records, for good (_dunacp/session/delete).", false,
		func(ctx context.Context, in *struct{ Body sessionRef }) (*out[deleted], error) {
			a, e := s.sessionAgent(in.Body.Agent, in.Body.SessionID)
			if e != nil {
				return nil, e.op()
			}
			return answer(deleted{true}, s.deleteFor(ctx, a, in.Body.SessionID))
		})
	register(api, g, "restartEngine", post, "Restart a dun session's engine (_dunacp/session/restart_engine).", false,
		func(ctx context.Context, in *struct{ Body sessionRef }) (*out[restarted], error) {
			a, e := s.sessionAgent(in.Body.Agent, in.Body.SessionID)
			if e != nil {
				return nil, e.op()
			}
			return answer(restarted{true}, s.restartEngine(a, in.Body.SessionID, "restart"))
		})
	register(api, g, "stopEngine", post, "Stop a dun session's engine (_dunacp/session/stop_engine).", false,
		func(ctx context.Context, in *struct{ Body sessionRef }) (*out[stopped], error) {
			a, e := s.sessionAgent(in.Body.Agent, in.Body.SessionID)
			if e != nil {
				return nil, e.op()
			}
			return answer(stopped{true}, s.restartEngine(a, in.Body.SessionID, "stop"))
		})
	register(api, g, "stopAll", post, "Stop a session's turn and everything downstream (_dunacp/session/stop_all).", false,
		func(ctx context.Context, in *struct{ Body sessionRef }) (*out[stopResult], error) {
			a, e := s.sessionAgent(in.Body.Agent, in.Body.SessionID)
			if e != nil {
				return nil, e.op()
			}
			return answer(s.stopAllSession(a, in.Body.SessionID), nil)
		})
	register(api, g, "stopLoop", post, "Stop a session's loop (_dunacp/loop/stop).", false,
		func(ctx context.Context, in *struct{ Body sessionRef }) (*out[loopStopped], error) {
			a, e := s.sessionAgent(in.Body.Agent, in.Body.SessionID)
			if e != nil {
				return nil, e.op()
			}
			return answer(loopStopped{s.loops.stopLoop(a.Name, in.Body.SessionID)}, nil)
		})

	s.registerHostOps(api, g)
	s.registerTrustOps(api, g)
	s.registerConfigOps(api, g)
}

// registerConfigOps registers the other writes (e's rest): living items,
// MCP config, projects, shares/use, push subscriptions, artifact chat,
// resolve.
func (s *Server) registerConfigOps(api huma.API, g *gat.Gateway) {
	post := http.MethodPost
	for _, u := range []struct{ id, op, summary string }{
		{"pokeLiving", proto.LivePoke, "Run a watch or artifact now (POST /plans/living/poke): the item, running."},
		{"pauseLiving", proto.LivePause, "Pause (body.paused) or resume an item (POST /plans/living/pause): the item."},
		{"writeLivingRaw", proto.LiveRaw, "Write a raw artifact's file, from body.version (POST /plans/living/raw): the item; 409 when it changed since."},
		{"editLivingScript", proto.LiveEditScript, "Edit an item's script to body.text (POST /plans/living/script): the item."},
	} {
		register(api, g, u.id, post, u.summary, false,
			func(ctx context.Context, in *struct{ Body liveWriteArgs }) (*out[plansvc.LiveItem], error) {
				return answer(s.liveItemDo(ctx, u.op, in.Body))
			})
	}

	for _, u := range []struct{ id, scope, summary string }{
		{"setMCPGlobal", "global", "The host's MCP servers and rules (PUT /mcp/global)."},
		{"setMCPProject", "project", "A project's MCP servers and rules, body.path its folder (PUT /mcp/project?path=)."},
		{"setMCPSession", "session", "A session's MCP servers and rules, body.agent and body.session (PUT /mcp/session?agent=&session=)."},
	} {
		register(api, g, u.id, post, u.summary+" A masked value keeps the stored one.", false,
			func(ctx context.Context, in *struct{ Body mcpScopeArgs }) (*out[saved], error) {
				b := in.Body
				return answer(saved{true}, s.mcpPut(u.scope, ScopeConfig{Servers: b.Servers, Rules: b.Rules}, b.Path, b.Agent, b.Session))
			})
	}
	register(api, g, "clearMCPProject", post, "Clear a project's MCP servers and rules (DELETE /mcp/project?path=).", false,
		func(ctx context.Context, in *struct{ Body projectArgs }) (*out[saved], error) {
			return answer(saved{true}, s.mcpClearProject(in.Body.Path))
		})

	for _, u := range []struct{ id, act, summary string }{
		{"markProject", "mark", "A folder is a project, or a subproject of the one holding it (POST /projects/mark)."},
		{"unmarkProject", "unmark", "Forget a project; nothing on disk changes (POST /projects/unmark)."},
		{"setProjectStatus", "status", "A project's done (runs the teardown), retry, force-done or reopen (POST /projects/status)."},
	} {
		register(api, g, u.id, post, u.summary+" Then GET /projects' answer.", false,
			func(ctx context.Context, in *struct{ Body projectArgs }) (*out[projectsAnswer], error) {
				return answer(s.projectDo(ctx, u.act, in.Body))
			})
	}
	register(api, g, "newSubproject", post, "New subproject from a prompt (POST /projects/new).", false,
		func(ctx context.Context, in *struct{ Body subprojectReq }) (*out[subprojectRes], error) {
			res, err := s.newSubproject(ctx, in.Body)
			if err != nil {
				return nil, projectErr(err).op()
			}
			return &out[subprojectRes]{Body: res}, nil
		})

	register(api, g, "useShare", post, "Use a paired host's provider or MCP server here (PUT /shares/use).", false,
		func(ctx context.Context, in *struct{ Body shareUseReq }) (*out[shareUse], error) {
			return answer(s.shareUseDo(ctx, true, in.Body))
		})
	register(api, g, "stopShare", post, "Stop using a paired host's provider or MCP server (DELETE /shares/use).", false,
		func(ctx context.Context, in *struct{ Body shareUseReq }) (*out[shareUse], error) {
			return answer(s.shareUseDo(ctx, false, in.Body))
		})

	register(api, g, "subscribePush", post, "Keep this browser's Web Push subscription (POST /push/subscriptions).", false,
		func(ctx context.Context, in *struct{ Body pushSubArgs }) (*out[saved], error) {
			return answer(saved{true}, s.pushSubscribe(true, in.Body))
		})
	register(api, g, "unsubscribePush", post, "Drop a Web Push subscription, by body.endpoint (DELETE /push/subscriptions).", false,
		func(ctx context.Context, in *struct{ Body pushSubArgs }) (*out[saved], error) {
			return answer(saved{true}, s.pushSubscribe(false, in.Body))
		})

	register(api, g, "bindArtifactChat", post, "Bind a file to a new sub-agent session under body.parent (POST /artifacts/chat).", false,
		func(ctx context.Context, in *struct{ Body artifactBindArgs }) (*out[artifactChat], error) {
			return answer(s.bindArtifact(in.Body))
		})
	register(api, g, "resolveRefs", post, "What each link is, a preview opened here where one can be (POST /resolve).", false,
		func(ctx context.Context, in *struct{ Body resolveArgs }) (*out[refAnswers], error) {
			return answer(refAnswers{s.resolveRefs(ctx, in.Body)}, nil)
		})
}

// saved is the answer of a write whose route answers 204.
type saved struct {
	Saved bool `json:"saved"`
}

// mcpScopeArgs is the MCP mutations' body: PUT /mcp/<scope>'s, with its
// query's path (project), agent and session (session).
type mcpScopeArgs struct {
	Servers []ServerEntry `json:"servers,omitempty"`
	Rules   string        `json:"rules,omitempty"`
	Path    string        `json:"path,omitempty" doc:"setMCPProject's: the project's absolute folder."`
	Agent   string        `json:"agent,omitempty" doc:"setMCPSession's."`
	Session string        `json:"session,omitempty" doc:"setMCPSession's."`
}

// registerTrustOps registers POST /host/trust/{ask,approve,deny} as
// mutations: the same hosttrust calls, with the same bytes. canon, sig
// and device are base64 strings, as the route's JSON carries them,
// decoded as encoding/json decodes the route's []byte.
func (s *Server) registerTrustOps(api huma.API, g *gat.Gateway) {
	post := http.MethodPost
	register(api, g, "askTrust", post, "Ask for a trust run of step (POST /host/trust/ask): the run, pending, with its draft for device.", false,
		func(ctx context.Context, in *struct{ Body trustAskArgs }) (*out[hosttrust.RunView], error) {
			dev, e := base64Arg("device", in.Body.Device)
			if e != nil {
				return nil, e.op()
			}
			return answer(s.trustAsk(ctx, in.Body.Step, in.Body.Arg, dev))
		})
	register(api, g, "approveTrust", post, "Approve a pending trust run with the device's signature over its draft (POST /host/trust/approve).", false,
		func(ctx context.Context, in *struct{ Body trustApproveArgs }) (*out[hosttrust.RunView], error) {
			var canon, sig, dev []byte
			var e *opErr
			for _, f := range []struct {
				name, v string
				to      *[]byte
			}{{"canon", in.Body.Canon, &canon}, {"sig", in.Body.Sig, &sig}, {"device", in.Body.Device, &dev}} {
				if *f.to, e = base64Arg(f.name, f.v); e != nil {
					return nil, e.op()
				}
			}
			return answer(s.trustApprove(ctx, in.Body.ID, canon, sig, dev, in.Body.Fingerprint))
		})
	register(api, g, "denyTrust", post, "Deny a pending trust run (POST /host/trust/deny).", false,
		func(ctx context.Context, in *struct{ Body trustDenyArgs }) (*out[hosttrust.RunView], error) {
			return answer(s.trustDeny(ctx, in.Body.ID, in.Body.Reason))
		})
}

// trustAskArgs is the mutation askTrust's body: POST /host/trust/ask's.
type trustAskArgs struct {
	Step   string `json:"step" doc:"grant, revoke, restart, remove-service or remove-user."`
	Arg    string `json:"arg,omitempty"`
	Device string `json:"device,omitempty" doc:"The asking device's Ed25519 key, base64; none: the first pinned."`
}

// trustApproveArgs is the mutation approveTrust's body: POST
// /host/trust/approve's, its bytes as base64 strings.
type trustApproveArgs struct {
	ID     string `json:"id"`
	Canon  string `json:"canon" doc:"The draft's canon, base64, as the run's draft carries it."`
	Sig    string `json:"sig" doc:"The device's Ed25519 signature over the draft's domain and canon, base64."`
	Device string `json:"device,omitempty" doc:"The approving device's key, base64; none: the first pinned."`
	// Fingerprint is the run's as the desk showed it; never filled in here.
	Fingerprint string `json:"fingerprint,omitempty" doc:"The run's fingerprint as the desk showed it beside the run (RunView.fingerprint)."`
}

// trustDenyArgs is the mutation denyTrust's body.
type trustDenyArgs struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
}

// base64Arg is an op's base64 field as bytes: standard base64, as
// encoding/json reads a []byte; nil for "". A bad one is the route's 400.
func base64Arg(name, v string) ([]byte, *opErr) {
	if v == "" {
		return nil, nil
	}
	b, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil, &opErr{http.StatusBadRequest, name + ": base64"}
	}
	return b, nil
}

// registerHostOps registers the host's and its agents' writes (e's rest):
// POST /agents/<act>, /setup-model, /edit-model, /providers/bless,
// GET and POST /nudges, /host/{upgrade,hide,model-check}.
func (s *Server) registerHostOps(api huma.API, g *gat.Gateway) {
	get, post := http.MethodGet, http.MethodPost
	for _, u := range []struct{ id, act, summary string }{
		{"refreshAgents", "refresh", "Detect the agents again (POST /agents/refresh): then GET /agents's answer."},
		{"setDefaultAgent", "default", "Agent body.id is New session's (\"\": the fallback) (POST /agents/default)."},
		{"followAgent", "follow", "Detect again and follow agent body.id's install (POST /agents/follow)."},
		{"installDun", "install", "Install the managed dun, body.kind \"dun\" (POST /agents/install)."},
	} {
		register(api, g, u.id, post, u.summary, false,
			func(ctx context.Context, in *struct{ Body *agentAct }) (*out[agentsAnswer], error) {
				var b agentAct
				if in.Body != nil {
					b = *in.Body
				}
				return answer(s.agentsDo(ctx, u.act, b))
			})
	}
	register(api, g, "setupModel", post, "Save dun's provider and model on this host (POST /setup-model). The key is never answered.", false,
		func(ctx context.Context, in *struct{ Body setupModelRequest }) (*out[setupModelAnswer], error) {
			return answer(s.setupModel(in.Body))
		})
	register(api, g, "editModel", post, "Edit a saved provider's model, URL or key (POST /edit-model). The key is never answered.", false,
		func(ctx context.Context, in *struct{ Body setupModelRequest }) (*out[setupModelAnswer], error) {
			return answer(s.editModel(in.Body))
		})
	register(api, g, "blessProvider", post, "The person's blessing of a provider, a model of it, or an agent, for zero data retention (POST /providers/bless).", false,
		func(ctx context.Context, in *struct{ Body blessRequest }) (*out[blessAnswer], error) {
			return answer(s.bless(in.Body))
		})
	register(api, g, "nudges", get, "The knobs of dun's config.json nudges the desk sets, as a new session reads them (GET /nudges).", false,
		func(ctx context.Context, _ *struct{}) (*out[nudgesAnswer], error) {
			return answer(nudgesNow(""), nil)
		})
	register(api, g, "setNudge", post, "Set or reset one of them through dun nudges' writer (POST /nudges); 409 when its env var wins.", false,
		func(ctx context.Context, in *struct{ Body nudgeSetRequest }) (*out[nudgesAnswer], error) {
			return answer(setNudge(in.Body))
		})
	register(api, g, "upgradeHost", post, "Upgrade once the turns in flight end (POST /host/upgrade): then GET /host's answer.", false,
		func(ctx context.Context, _ *struct{}) (*out[hostAnswer], error) {
			return answer(s.upgradeHost())
		})
	register(api, g, "hideAgent", post, "Hide or show an agent in New session's list (POST /host/hide): then GET /host's answer.", false,
		func(ctx context.Context, in *struct{ Body hideArgs }) (*out[hostAnswer], error) {
			return answer(s.hideAgent(ctx, in.Body))
		})
	register(api, g, "modelCheck", get, "What a provider's models list says to a key, up to 10 s (POST /host/model-check). The key goes only to that URL.", false,
		func(ctx context.Context, in *struct {
			URL string `query:"url" required:"true"`
			Key string `query:"key" doc:"None: no Authorization."`
		}) (*out[ModelCheck], error) {
			return answer(modelCheckFor(ctx, modelCheckArgs{URL: in.URL, Key: in.Key}), nil)
		})
}

// answerSetup is setup's answer: nil, nil is a desk that went while it
// waited.
func answerSetup(ctx context.Context, st *DundStatus, e *opErr) (*out[DundStatus], error) {
	if e == nil && st == nil {
		return nil, huma.NewError(http.StatusServiceUnavailable, "the request ended while it waited: "+context.Cause(ctx).Error())
	}
	if e != nil {
		return nil, e.op()
	}
	return &out[DundStatus]{Body: *st}, nil
}

// sessionRef names a session: its agent (/a/<agent>/acp) and its id.
type sessionRef struct {
	Agent     string `json:"agent" doc:"The agent the session is on: its /a/<agent>/acp."`
	SessionID string `json:"sessionId"`
}

// planAnswer is the mutation answerPlan's body: POST /plans/answer's
// (liveAnswer), field for field. Fields, not embedded structs: gat's
// in-process call leaves an embedded struct's fields of an input unset.
type planAnswer struct {
	ID      string `json:"id"`
	Choice  string `json:"choice,omitempty"`
	Pick    *int   `json:"pick,omitempty"`
	Approve *bool  `json:"approve,omitempty"`
	Note    string `json:"note,omitempty"`
	Reject  bool   `json:"reject,omitempty"`
	Ask     string `json:"ask,omitempty"`
	Version int    `json:"version,omitempty"`
	DocHash string `json:"docHash,omitempty" doc:"An approval of a document: the hash of the text the client showed (sha256:<hex>)."`
	// Result is any JSON value; the op marshals it for answerPlan.
	Result any           `json:"result,omitempty"`
	Items  []int         `json:"items,omitempty"`
	Report *reviewReport `json:"report,omitempty"`
}

// sessionArchive is the mutation archiveSession's body: the method's params.
// Fields, not embedded structs (planAnswer).
type sessionArchive struct {
	Agent     string `json:"agent" doc:"The agent the session is on: its /a/<agent>/acp."`
	SessionID string `json:"sessionId"`
	Reason    string `json:"reason" doc:"done, abandoned, superseded, duplicate or blocked."`
	Note      string `json:"note,omitempty"`
	Review    bool   `json:"review,omitempty"`
	Title     string `json:"title,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
}

type deleted struct {
	Deleted bool `json:"deleted"`
}

type restarted struct {
	Restarted bool `json:"restarted"`
}

type stopped struct {
	Stopped bool `json:"stopped"`
}

// loopStopped is _dunacp/loop/stop's answer: whether a loop was stopped.
type loopStopped struct {
	Stopped bool `json:"stopped"`
}

// sessionAgent is agent's Agent for a session-admin op on sid: the
// ACP method's own checks (sessionId required), and the route's 404 for
// an agent this host does not have.
func (s *Server) sessionAgent(agent, sid string) (*Agent, *opErr) {
	if sid == "" {
		return nil, &opErr{http.StatusBadRequest, "sessionId is required"}
	}
	a := s.agent(agent)
	if a == nil {
		return nil, &opErr{http.StatusNotFound, "no agent " + agent}
	}
	return a, nil
}

// replyPeer is an in-process caller, as msg.go's gatewayPeer: no desk
// is it, so a broadcast that leaves the caller out leaves no desk out.
// It keeps the first message it is sent: the answer.
type replyPeer chan msg

func (p replyPeer) send(m msg) {
	select {
	case p <- m:
	default:
	}
}

// deleteFor is the mutation deleteSession: deleteSession with an
// in-process caller, so its session_mark goes to every desk on the
// session; it waits for closeWith's answer (the agent's to session/close).
func (s *Server) deleteFor(ctx context.Context, a *Agent, sid string) *opErr {
	p := make(replyPeer, 1)
	s.deleteSession(a, p, json.RawMessage("1"), sid)
	select {
	case <-p:
		return nil
	case <-ctx.Done():
		return &opErr{http.StatusGatewayTimeout, "deleted; the agent did not answer session/close before the request ended"}
	}
}
