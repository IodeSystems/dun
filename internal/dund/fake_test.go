package dund

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/proto"
)

// fakeSpawner starts in-process engines that speak the protocol: a session
// event (the --resume id, or a new one), ready, and per user message an
// echo, a reply and done. "crash" as a message makes it exit at once.
type fakeSpawner struct {
	mu     sync.Mutex
	spawns [][]string // the args of every spawn
	got    []string   // what the engines received (record)
	n      atomic.Int64
	fail   error
	// slowAuto: a message starting "[automatic] " runs as a slow turn, as
	// a resumed agent's continue would.
	slowAuto atomic.Bool
	// ready is the build its engines' ready event says ("": an engine from
	// before Ready.Version).
	ready string
	// oldTmp: its engines' ready lists no proto.CapPrivateTmp, as an
	// engine before v0.27 (gatejobs.go).
	oldTmp atomic.Bool
	// untilRuns: an until control starts (or, off, ends) a run its engine
	// says is under way (proto.Until), as a plan owner's does.
	untilRuns atomic.Bool
	// live are the engines running now, and most the most at once of those
	// started with --resume (dund's own starts on a registered session:
	// plan owners in the plan tests).
	live, most atomic.Int64
	// pending is the question each session's engine left open when it
	// stopped ("replayask"), by session id: as the harness's
	// <session>.pending.json, which the next engine asks again with the
	// same ask id (harness replay.go).
	pending map[string]string
	ran     map[string]bool // the sessions an engine has run for
	// gate, when set, holds each engine after it has named its session
	// and said ready, before it reads its input: an engine still starting
	// (a message sent meanwhile waits in its stdin).
	gate chan struct{}
	// written, with gate, is closed as dund starts writing a user
	// message to a held engine's input.
	written chan struct{}
	// pidBase, when set, gives each engine a process id (pider): the n-th
	// engine's is pidBase+n.
	pidBase int
	// peerTurns: a waking peer message runs a turn (Turn, a reply, Done),
	// as the engine's wake does; peerGate, when set, holds that turn's
	// start until it is closed.
	peerTurns atomic.Bool
	peerGate  chan struct{}
	// clients are the client engines asked (SpawnClient), in order.
	clients []ClientEngine
}

// SpawnClient is Spawn, recording how the client asked its engine to start.
func (f *fakeSpawner) SpawnClient(workspace string, args []string, ce ClientEngine) (Engine, error) {
	f.mu.Lock()
	f.clients = append(f.clients, ce)
	f.mu.Unlock()
	return f.Spawn(workspace, args)
}

func (f *fakeSpawner) clientEngines() []ClientEngine {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.clients)
}

// signalWriter closes ch once a Write carries a user message, then
// writes through.
type signalWriter struct {
	io.WriteCloser
	once sync.Once
	ch   chan struct{}
}

func (w *signalWriter) Write(b []byte) (int, error) {
	if strings.Contains(string(b), `"type":"user"`) {
		w.once.Do(func() { close(w.ch) })
	}
	return w.WriteCloser.Write(b)
}

// pendingAsk is session id's open replayable question, "" for none.
func (f *fakeSpawner) pendingAsk(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pending[id]
}

func (f *fakeSpawner) setPending(id, ask string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending == nil {
		f.pending = map[string]string{}
	}
	if ask == "" {
		delete(f.pending, id)
		return
	}
	f.pending[id] = ask
}

func (f *fakeSpawner) Spawn(workspace string, args []string) (Engine, error) {
	f.mu.Lock()
	f.spawns = append(f.spawns, slices.Clone(args))
	err, ready := f.fail, f.ready
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	n := f.n.Add(1)
	id := fmt.Sprintf("s%d", n)
	resumed := false
	if i := slices.Index(args, "--resume"); i >= 0 {
		// A device-made id with no conversation yet (CreateNamed) is a new
		// session under that id: nothing to replay.
		id, resumed = args[i+1], !(proto.ValidDeviceSessionID(args[i+1]) && !f.hasRun(args[i+1]))
	}
	f.mu.Lock()
	if f.ran == nil {
		f.ran = map[string]bool{}
	}
	f.ran[id] = true
	gate, written := f.gate, f.written
	f.mu.Unlock()
	e := &fakeEngine{done: make(chan struct{}), sp: f, resumed: resumed, ready: ready, counted: resumed, gate: gate, oldTmp: f.oldTmp.Load()}
	if f.pidBase > 0 {
		e.pid = f.pidBase + int(n)
	}
	if resumed {
		n := f.live.Add(1)
		for m := f.most.Load(); n > m && !f.most.CompareAndSwap(m, n); m = f.most.Load() {
		}
	}
	var inW io.WriteCloser
	e.in, inW = io.Pipe()
	e.stdin = inW
	if gate != nil && written != nil {
		e.stdin = &signalWriter{WriteCloser: inW, ch: written}
	}
	e.stdoutR, e.stdoutW = io.Pipe()
	go e.run(id)
	return e, nil
}

// hasRun reports whether an engine of session id has run before.
func (f *fakeSpawner) hasRun(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ran[id]
}

// record notes what an engine received ("user <id>: <text>",
// "interrupt <id>: <reason>").
func (f *fakeSpawner) record(s string) {
	f.mu.Lock()
	f.got = append(f.got, s)
	f.mu.Unlock()
}

func (f *fakeSpawner) received() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

func (f *fakeSpawner) spawnArgs() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.spawns)
}

type fakeEngine struct {
	in      *io.PipeReader
	stdin   io.WriteCloser
	stdoutR *io.PipeReader
	stdoutW *io.PipeWriter
	done    chan struct{}
	once    sync.Once
	sp      *fakeSpawner
	resumed bool   // started with --resume: it replays a history, as dun does
	echoID  string // set by the toolpair/deliveredmsg cases
	ready   string // its ready event's Version
	oldTmp  bool   // its ready lists no proto.CapPrivateTmp
	counted bool   // in sp.live
	gate    chan struct{}
	pid     int        // its process id (pider); 0 none
	emitMu  sync.Mutex // a held peer turn emits off the input loop
}

func (e *fakeEngine) PID() int { return e.pid }

func (e *fakeEngine) emit(enc *json.Encoder, p any) {
	ev := proto.NewEvent(p)
	ev.TS = time.Now()
	e.emitMu.Lock()
	defer e.emitMu.Unlock()
	_ = enc.Encode(ev)
}

func (e *fakeEngine) run(id string) {
	defer e.end()
	enc := json.NewEncoder(e.stdoutW)
	e.emit(enc, &proto.Session{ID: id})
	if e.resumed {
		e.emit(enc, &proto.History{Items: []proto.HistoryItem{{Kind: "user", Content: "earlier"}}})
	}
	var caps []string
	if !e.oldTmp {
		caps = []string{proto.CapPrivateTmp}
	}
	e.emit(enc, &proto.Ready{Tools: []string{"exec"}, Version: e.ready, Caps: caps})
	if e.gate != nil {
		<-e.gate
	}
	sc := bufio.NewScanner(e.in)
	slow, asking := false, false
	hang := false  // "hang": it ignores the stop command, as a wedged engine
	jobOn := false // "job" until "endjob" or a stop-all
	replayAsk := ""
	if a := e.sp.pendingAsk(id); a != "" { // asked again, as the harness's Replay does
		e.sp.record("reasked " + id + ": " + a)
		e.emit(enc, &proto.Turn{Kind: "continue"})
		e.emit(enc, &proto.Ask{AskID: a, Question: "Which one?", Options: []string{"a", "b"}, NoCustom: true})
		slow, asking, replayAsk = true, true, a
	}
	for sc.Scan() {
		var c proto.Command
		if json.Unmarshal(sc.Bytes(), &c) != nil {
			continue
		}
		switch p := c.Payload.(type) {
		case *proto.User:
			e.sp.record("user " + id + ": " + p.Content)
			if f := strings.Fields(p.Content); len(f) == 3 && f[0] == "moved" { // into a worktree: path, branch
				e.emit(enc, &proto.Workspace{Path: f[1], Branch: f[2]})
				continue
			}
			if js, ok := strings.CutPrefix(p.Content, "plan "); ok { // its plan changed: the rows, as JSON (proto.Plan)
				var rows []proto.PlanNode
				_ = json.Unmarshal([]byte(js), &rows)
				e.emit(enc, &proto.Plan{Total: len(rows), Rows: rows})
				continue
			}
			if p.Content == "steprun" { // a step's child's turn: its end carries its run (proto.Done.Step)
				e.emit(enc, &proto.UserEcho{Content: p.Content})
				e.emit(enc, &proto.Turn{Kind: "user"})
				e.emit(enc, &proto.Message{Role: "assistant", Content: "re: steprun"})
				e.emit(enc, &proto.Done{Step: &proto.StepRun{Rounds: 7, TokensIn: 900, Written: []string{"a.txt"}}})
				continue
			}
			if js, ok := strings.CutPrefix(p.Content, "peer-request "); ok { // ask dund, as dun_list/dun_msg do
				var req proto.PeerRequest
				_ = json.Unmarshal([]byte(js), &req)
				e.emit(enc, &req)
				continue
			}
			if strings.HasPrefix(p.Content, resumePrefix) && e.sp.slowAuto.Load() {
				e.emit(enc, &proto.UserEcho{Content: p.Content})
				e.emit(enc, &proto.Turn{Kind: "user"})
				slow = true
				continue
			}
			if v, ok := strings.CutPrefix(p.Content, "spend "); ok { // a turn whose calls cost v USD in all ("none": no cost reported); "<v> budget <b>": its cost budget b
				sp := &proto.Spend{Calls: 3}
				if cost, b, ok := strings.Cut(v, " budget "); ok {
					var f float64
					_, _ = fmt.Sscan(b, &f)
					v, sp.CostBudget = cost, &f
				}
				if v != "none" {
					var f float64
					_, _ = fmt.Sscan(v, &f)
					sp.Session, sp.Currency, sp.CostedCalls = &f, "USD", 3
				}
				e.emit(enc, &proto.UserEcho{Content: p.Content})
				e.emit(enc, &proto.Turn{Kind: "user"})
				e.emit(enc, sp)
				e.emit(enc, &proto.Done{})
				continue
			}
			switch p.Content {
			case "untildone": // a turn after which its /until run stops (plan blocked or done)
				e.emit(enc, &proto.UserEcho{Content: p.Content})
				e.emit(enc, &proto.Turn{Kind: "user"})
				e.emit(enc, &proto.Until{Running: false})
				e.emit(enc, &proto.Done{})
				continue
			case "crash":
				return
			case "slow": // a turn that runs until "finish" or an interrupt
				e.emit(enc, &proto.UserEcho{Content: p.Content})
				e.emit(enc, &proto.Turn{Kind: "user"})
				slow = true
				continue
			case "slowtool": // slow, with a tool call in flight
				e.emit(enc, &proto.UserEcho{ID: "u-" + id, Content: p.Content})
				e.emit(enc, &proto.Turn{Kind: "user"})
				e.emit(enc, &proto.ToolCall{CallID: "c1", Tool: "exec", Args: map[string]any{"cmd": "make deploy"}})
				slow = true
				continue
			case "editorfs": // an fs read and write through the editor (file text in the events)
				e.emit(enc, &proto.EditorFs{ID: "fs1", Op: "read", Path: "/w/a.go"})
				e.emit(enc, &proto.EditorFs{ID: "fs2", Op: "write", Path: "/w/a.go", Content: fsMarker})
				e.emit(enc, &proto.Done{})
				continue
			case "toolpair": // one user message, one tool call and its result, one reply
				e.emit(enc, &proto.UserEcho{ID: "u-" + id, Content: p.Content})
				e.emit(enc, &proto.Turn{Kind: "user"})
				e.emit(enc, &proto.ToolCall{CallID: "ct", Tool: "exec", Args: map[string]any{"cmd": "go test ./..."}})
				e.emit(enc, &proto.ToolResult{CallID: "ct", Tool: "exec", Result: "ok", ElapsedMS: 42})
				e.emit(enc, &proto.Message{Role: "assistant", Content: "done: " + p.Content, ID: "m-" + id})
				e.emit(enc, &proto.Done{})
				continue
			case "deliveredmsg": // a turn running, a message queued, then lifted into a tool result
				e.echoID = "u-" + id
				e.emit(enc, &proto.UserEcho{ID: e.echoID, Content: p.Content, Queued: true})
				e.emit(enc, &proto.Turn{Kind: "user"})
				slow = true
				continue
			case "lift": // the turn reads the queued message: its tool result carries it
				if slow {
					e.emit(enc, &proto.ToolCall{CallID: "cl", Tool: "exec", Args: map[string]any{"cmd": "make"}})
					e.emit(enc, &proto.ToolResult{CallID: "cl", Tool: "exec", Result: "ok", ElapsedMS: 1})
					e.emit(enc, &proto.Delivered{IDs: []string{e.echoID}, CallID: "cl"})
					slow = false
					e.emit(enc, &proto.Done{})
				}
				continue
			case "agent": // a sub-agent, running until "endagent"
				e.emit(enc, &proto.Agents{Agents: []proto.AgentInfo{{ID: 2, State: "running", Prompt: "fix the build"}}})
				continue
			case "childev": // an older engine's event for its in-process child 2
				ev := proto.NewEvent(&proto.Message{Role: "assistant", Content: "child re: old"})
				ev.TS, ev.Session = time.Now(), id+".2"
				_ = enc.Encode(ev)
				continue
			case "endagent":
				e.emit(enc, &proto.Agents{Agents: []proto.AgentInfo{{ID: 2, State: "idle", Prompt: "fix the build"}}})
				continue
			case "news": // a wake the engine held (proto.UpgradeHold)
				e.emit(enc, &proto.WakeHeld{Count: 1})
				continue
			case "finish":
				if slow {
					slow = false
					e.emit(enc, &proto.Done{})
				}
				continue
			case "hang": // a turn whose engine no longer heeds the stop command
				e.emit(enc, &proto.UserEcho{Content: p.Content})
				e.emit(enc, &proto.Turn{Kind: "user"})
				slow, hang = true, true
				continue
			case "replayask": // ask_user in a replayable call: a stop suspends it (harness replay.go)
				e.emit(enc, &proto.UserEcho{Content: p.Content})
				e.emit(enc, &proto.Turn{Kind: "user"})
				replayAsk = "ask-" + id
				e.sp.setPending(id, replayAsk)
				e.emit(enc, &proto.Ask{AskID: replayAsk, Question: "Which one?", Options: []string{"a", "b"}, NoCustom: true})
				slow, asking = true, true
				continue
			case "ask": // a turn that asks the user (ask_user) and waits for the answer
				e.emit(enc, &proto.UserEcho{Content: p.Content})
				e.emit(enc, &proto.Turn{Kind: "user"})
				e.emit(enc, &proto.Ask{Question: "Which one?", Options: []string{"a", "b"}, NoCustom: true})
				slow, asking = true, true
				continue
			case "job": // a background job, running until "endjob"
				jobOn = true
				e.emit(enc, &proto.Jobs{Jobs: []proto.JobInfo{{ID: 3, Command: "go test ./...", State: "running"}}})
				continue
			case "endjob":
				jobOn = false
				e.emit(enc, &proto.Jobs{Jobs: []proto.JobInfo{{ID: 3, Command: "go test ./...", State: "done"}}})
				continue
			}
			e.emit(enc, &proto.UserEcho{Content: p.Content})
			e.emit(enc, &proto.Turn{Kind: "user"})
			e.emit(enc, &proto.Message{Role: "assistant", Content: "re: " + p.Content})
			e.emit(enc, &proto.Done{})
		case *proto.Answer:
			e.sp.record("answer " + id + ": " + p.Value)
			if asking {
				asking, slow = false, false
				if replayAsk != "" {
					e.sp.setPending(id, "")
					replayAsk = ""
				}
				e.emit(enc, &proto.Answered{Value: p.Value})
				e.emit(enc, &proto.Done{})
			}
		case *proto.AgentCmd:
			e.sp.record("agent " + id + ": " + p.Action + " " + p.ID)
		case *proto.LoopFire:
			// dund's plan firing: recorded like any command, and answered
			// the way the engine answers — a plan-alone firing starts a
			// step (not skipped), a named step is one a child already
			// works, so the run skips (dund counts it as gated).
			rec := fmt.Sprintf("loopfire %s: loop %d", id, p.Loop)
			if p.Step != "" {
				rec += fmt.Sprintf(" step %q", p.Step)
			}
			e.sp.record(rec)
			if p.Step == "" {
				e.emit(enc, &proto.LoopFireDone{Loop: p.Loop, Started: []string{"1"}})
			} else {
				e.emit(enc, &proto.LoopFireDone{Loop: p.Loop, Skipped: true, Why: "step " + p.Step + " already has a sub-agent"})
			}
		case *proto.PeerMsg:
			e.sp.record(fmt.Sprintf("peer %s: from %s (%s) wake=%v: %s", id, p.FromName, p.From, p.Wake, p.Text))
			if p.Step != nil { // a step's child's report (proto.StepReport)
				js, _ := json.Marshal(p.Step)
				e.sp.record("stepreport " + id + ": " + string(js))
			}
			if p.Human {
				e.sp.record("human peer " + id + ": " + p.Text)
			}
			if p.Wake && e.sp.peerTurns.Load() {
				e.sp.mu.Lock()
				g := e.sp.peerGate
				e.sp.mu.Unlock()
				turn := func() {
					e.emit(enc, &proto.Turn{Kind: "continue"})
					e.emit(enc, &proto.Message{Role: "assistant", Content: "read: " + p.Text})
					e.emit(enc, &proto.Done{})
				}
				if g == nil {
					turn()
					continue
				}
				// Held off the input loop: the engine still reads its
				// input (a stop), as a real one's pipe takes it.
				text := p.Text
				go func() {
					select {
					case <-g:
					case <-e.done:
						return
					}
					select {
					case <-e.done:
					default:
						e.sp.record("peerturn " + id + ": " + text)
						turn()
					}
				}()
			}
		case *proto.ControlCmd:
			e.sp.record("control " + id + ": " + p.ID + " " + p.Action)
			if p.ID == "finish" && slow { // a slow turn's end with no message of the person's (Activity sees none written)
				slow = false
				e.emit(enc, &proto.Message{Role: "assistant", Content: "finished"})
				e.emit(enc, &proto.Done{})
			}
			if p.ID == "until" && e.sp.untilRuns.Load() { // a run under way, as /until plan starts one
				e.emit(enc, &proto.Until{Running: p.Action != "off"})
			}
			if p.ID == "stop-all" { // harness StopAll, answered as cmd/dun stopAllCmd answers it
				var r proto.StopAllResult
				if slow {
					slow, asking, r.Turn = false, false, true
					e.emit(enc, &proto.Done{Reason: "interrupted"})
				}
				if jobOn {
					jobOn = false
					r.Jobs = []string{"job #3 killed — `go test ./...`"}
					e.emit(enc, &proto.Jobs{Jobs: []proto.JobInfo{{ID: 3, Command: "go test ./...", State: "killed"}}})
				}
				ans, _ := json.Marshal(r)
				e.emit(enc, &proto.ControlEvent{ID: "stop-all", Action: p.Action, Message: string(ans)})
			}
			if p.ID == "plan-deadline" { // the switch, refused as cmd/dun answers a refused edit (harness PlanDeadlineCmd)
				e.emit(enc, &proto.ControlEvent{ID: "plan-deadline", Action: p.Action, Message: proto.PlanDeadlineRefused + "step 2, the fallback, is done"})
			}
			if p.ID == "subject-edit" { // a discussion's change, made on this plan (cmd/dun subjectEditCmd)
				var r proto.SubjectReq
				_ = json.Unmarshal([]byte(p.Action), &r)
				ans, _ := json.Marshal(map[string]string{"text": r.Kind + " by " + r.ChildName + " on " + r.Key})
				e.emit(enc, &proto.ControlEvent{ID: "subject-edit", Action: r.RID, Message: string(ans)})
			}
		case *proto.UpgradeHold:
			e.sp.record(fmt.Sprintf("hold %s: %v gen %d", id, p.On, p.Gen))
		case *proto.ServersChanged:
			e.sp.record("servers " + id)
		case *proto.ServiceNotice:
			// dund's notices are quiet (they start no turn); one that would
			// wake the engine is recorded apart, so a test sees it.
			// The real engine shows each to its clients (cmd/dun/peers.go).
			e.emit(enc, &proto.Notification{Kind: "service", Text: p.Text})
			if p.Quiet {
				e.sp.record("notice " + id + ": " + p.Text)
			} else {
				e.sp.record("waking notice " + id + ": " + p.Text)
			}
		case *proto.PeerReply:
			b, _ := json.Marshal(p)
			e.sp.record("reply " + id + ": " + string(b))
		case *proto.Interrupt:
			e.sp.record("interrupt " + id + ": " + p.Reason)
			if slow {
				slow, asking = false, false
				e.emit(enc, &proto.Done{Reason: "interrupted"})
			}
		case *proto.Stop:
			e.sp.record("stop " + id)
			if hang {
				continue
			}
			e.emit(enc, &proto.Exit{Reason: "stopped"})
			return
		}
	}
}

func (e *fakeEngine) end() {
	e.once.Do(func() {
		if e.counted {
			e.sp.live.Add(-1)
		}
		_ = e.stdoutW.Close()
		_ = e.in.Close()
		close(e.done)
	})
}

func (e *fakeEngine) Stdin() io.Writer  { return e.stdin }
func (e *fakeEngine) Stdout() io.Reader { return e.stdoutR }
func (e *fakeEngine) Wait() error       { <-e.done; return nil }
func (e *fakeEngine) Kill() {
	e.sp.record("kill")
	e.end()
}
