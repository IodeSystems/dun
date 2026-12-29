---
question: Which sub-agent checks in internal/harness does increment 6 (one agent kind) replace, and with what?
source: Increment 6.0, 2026-12-28, at dev@82c2f5a9. The architecture review of increment 6 (docs/notes/coordinators-and-asks.md "Increment 6, in steps"). Graph: docs/graphs/coordinators-and-asks.yaml.
---

# Increment 6: the sub-agent checks in the harness

Every non-test site in internal/harness that asks "is this harness an
in-process sub-agent": `isChild()`, `h.parent != nil`, `h.parent == nil`,
and the same test on another receiver (`s.parent`, `r.parent`,
`root.parent`, `p.parent`, `ch.parent`, a walk to the root). Read at
dev@82c2f5a9 with:

```sh
grep -rnE 'isChild\(\)|\b[a-z]+\.parent (!=|==) nil' internal/harness --include=*.go | grep -v _test.go
```

## Counts

| check | sites | grant | has-a-spawner | delete |
|---|---|---|---|---|
| `isChild()` (the definition included) | 79 | 5 | 24 | 50 |
| `h.parent != nil` | 29 | 14 | 2 | 13 |
| `h.parent == nil` | 13 | 0 | 3 | 10 |
| another receiver, or a root walk | 21 | 2 | 5 | 14 |
| **all** | **142** | **21** | **34** | **87** |

The review's "about 79" is the `isChild()` count. `isChild()` and
`h.parent != nil` together: 108 (19 grant, 26 has-a-spawner, 63 delete).

## The fates

- **grant** (21): a right the spawner gives or withholds. It moves to the
  typed Grant on dund's registry record (6b), which dund enforces; the
  engine reads it from what dund sends at start. By field: may-spawn 14
  (every spawn path: `agent run`, plan spawn, delegate, discussions,
  artifact chat, loop fire, conduct, `discuss --say`), data policy 4 (the
  file-access ask, the client's editor FS), MCP server ids 2, outbox 1.
  None is the sandbox: the sandbox check is subisolation.go and spawnBox,
  not a parent test.
- **has-a-spawner** (34): behaviour that differs because someone other
  than the person spawned the session: the child prompt, brief-only memory,
  no person watching, the parent's deadline. dund tells the engine at
  start (6b), from SpawnedBy. 10 of them are a discussion's subject
  (revise, propose, interpret, the Your-ask and item guards): dund's
  subject map sends it (6e).
- **delete** (87): plumbing of the shared engine: a walk to the root's
  manager, ledger, socket or ask; the in-process ids (`S.n`); root-only
  state a spawned session already writes for itself (until, replay, budget
  file, session index, plan checks). A plan owner, a spawned session
  today, runs each of these paths with `isChild()` false; a spawned child
  does the same. Deleted with the in-process path (6c to 6g; most in 6g).

A has-a-spawner site that only a person-watched session needs (the
title_for_user parameter, watchLines, settle, inChat) could become a
NonInteractive-style config flag instead. Left as has-a-spawner: the
spawner is the reason, and one field (SpawnedBy) carries it.

## 6b: which grant sites moved (2026-12-28)

15 of the 21 read the grant now; 6 wait for 6c to 6g.

- **Moved: may-spawn, all 14.** Each reads `h.noSpawn()` (harness
  grant.go): an in-process child, or a session dund started with
  `--no-spawn`. The refusal names which (`spawnRefusal`, `noSpawnWords`).
  dund refuses the plan spawn too (internal/dund grants.go). interpret.go
  handOver and planspawn.go delegateSpawn keep their `isChild()` words for
  an in-process child and add the grant's check beside it.
- **Moved: MCP server ids, 1 of 2.** mcpxscope.go MCPScope refuses an add
  or enable of a server not in `--mcp-servers`; the engine's resolve drops
  servers not in it (nodir.go withoutDirServers); dund refuses the share.
- **Waiting (6c to 6g): childOwn** (servers_share.go): an in-process
  child's own instances. A spawned child's servers are its grant's already.
- **Waiting: data policy, all 4** (editorfs.go twice, fileaccess.go twice):
  an in-process child reaches its root's client FS and Ask. A spawned
  session asks in its own session, at the grant's `--data`.
- **Waiting: outbox, 1** (outbox.go outboxSection): an in-process child's
  line. A spawned session starts at the grant's `--outbox`.

## 6c: the 6 waiting sites, for a brief's child (2026-12-28)

A brief's child is a spawned session now: none of the 6 runs for it. It
starts with dund's grant flags (`--mcp-servers`, `--data`, `--outbox`,
`--no-spawn`; 6b), resolves its own servers (childOwn's job), asks in its
own session (the data policy's 4) and reads its outbox line from
`--outbox`. The 6 sites stay for the in-process children left: a
discussion's and an artifact chat's (6e); 6g deletes them. A step's child
is a spawned session since 6d: none of the 6 runs for it either.

## 6e: the 6 waiting sites, deleted (2026-12-29)

No child runs in its parent's engine since 6e: a discussion and an
artifact chat are spawned sessions. The 6 sites went:

- childOwn (servers_share.go): a spawned session resolves its own
  servers.
- editorfs.go editorFSOn and editorFSCall: the session's own editor, no
  walk to a root.
- fileaccess.go fileAsk (2): a session asks in its own chat, at its
  grant's `--data`.
- outbox.go outboxSection: the child's line, and plansvc.OutboxChildLine.
  A spawned session reads `--outbox` and gets the session's rule.

A review's discussion keeps its host's read-only workspace by reading
its spawner's session-scope paths after its own (fileadd.go
sessionChain), not by an in-process parent
(TestFileTools_ReviewDiscussionKeepsTheHostsReadOnlyWorkspace).

### 6e's lost coverage, restored (2026-12-29)

6e removed four tests whose root-session assertions needed an
in-process child. Each came back without one:

- Test_BashLsMonitor (ls_test.go): the root's ls, monitor, match,
  mute and end. Another session's engine (a spawned child's) lists no
  job of the root's and kills none.
- TestMCP_Scope (mcpctl_test.go): the model's token refused, the
  person's token file, the switch and its notice. A spawned child whose
  grant names no server is refused the enable, the person's token too.
- Test_BashInTheChatCapsTheForegroundWait (toolinput_test.go): the
  chat's 60 s cap and bash's words; `--non-interactive` keeps 5 min. A
  step's child (`--step-of`) keeps 5 min again: its spawner waits on its
  report, no person on its turn (inChat; lost in 6d).
- TestSession_ShowParentSessions (sessionctl_test.go): the root's show,
  "No parent", `dunctl sessions`. A spawned child's parent: 6f.

## 6f: the readers deleted (2026-12-29)

subAgent, h.agents and their readers went (docs/notes/
coordinators-and-asks.md "6f views"). The 87 delete sites' readers of
h.agents (agent ls, setJobWait, the agents event, stop-all's children,
the fold's in-flight list, the turn stats' count, the plan's child
release) are gone; `agent ls`, `session show`, `session parent` read
dund's rows by `spawned_by` (sessionctl.go childRows). Left for 6g:
isChild() (66 sites, each false: only tests set Config.Parent),
Config.Parent, AgentID (deleted in 6g, below).

## 6g: the check deleted (2026-12-29)

isChild() and its 66 sites, Harness.parent and its ~40, Config.Parent,
Config.AgentID and Harness.agentID went (docs/notes/coordinators-and-asks.md
"6g"). Each `if h.isChild()` branch was false (only tests set Parent): the
branch went, the root's path stayed. root() went with them (105 calls are
`h`). With them went what only a child used: ragRoot, managerFor and
ownsMgr, a child's own MCP instances, mcpxOwner, restartOwner, mgrFor,
childCaller, agentPath, childID, the tracer's child scope, the plan file's
multi-writer check (planWriters, planCheckChild), ledgerAgentNum,
systemMemoryChild, the child prompt (systemChild, `child-prompt.md`), and
OnNudge's agent number. Tests of the child path went; tests with a child
half kept their root assertions.

Kept: ctl.RoleChild and the socket's role checks (parentOnly, mcpctl,
memoryctl): the socket grants RoleParent to every caller now, so they
refuse nothing in production; ctl's tests use the role. Removing the role
is ctl's change, not this step's. `tell.num` and `ownerNum` read an older
plan's `child N` owner line (a legacy row).

## MCP per child, measured

The question: which server is the review's ~12 MB per spawned child with
`instance: session`? **The `structure` built-in** (`dun mcp structure`),
fixed at `session`: 12.2 MB private, 17.3 MB PSS. A second per-child
server the review did not count: **the poly-lsp proxy** (fixed at
`workspace`): 15.9 MB private, 26.5 MB PSS, one per engine, its daemon
shared.

Run: dev@82c2f5a9, 2026-12-28, load 47 at the start, 29 at the readings.
A throwaway DUN_HOME under the session scratchpad (`env -i` with HOME,
DUN_HOME, XDG_RUNTIME_DIR and the XDG dirs there; dund's socket in it);
dun and dund built from the worktree; `dund serve --dun <built dun>`; a
stub OpenAI-compatible model on loopback. The scratch mcp.json switched
on structure, poly-lsp (poly-lsp-mcp v0.5.5) and raglit (v0.11.1), the
pinned binaries fetched from release/deps.json's URLs, sha256 checked.
The child: the root ran `dunctl plan spawn` (dund registered it with
`spawned_by` the root, an engine of its own). For comparison, `dunctl
agent run --brief` started an in-process child. Read from
/proc/<pid>/smaps_rollup after one stub turn each. KiB:

| process | instance | RSS | PSS | PSS anon | private |
|---|---|---|---|---|---|
| dund, no shared upstream running | - | 53,304 | 51,542 | 31,248 | 51,536 |
| engine, no MCP server | - | 48,864 | 21,288 | 15,880 | 15,988 |
| root engine, after an in-process child | - | 59,724 | 29,144 | 20,876 | 22,228 |
| spawned child's engine | - | 58,548 | 27,609 | 19,748 | 20,192 |
| `dun mcp structure`, the root's | session | 41,268 | 17,278 | 12,780 | 13,096 |
| `dun mcp structure`, the child's | session | 42,288 | 17,307 | 12,064 | 12,248 |
| poly-lsp-mcp proxy, the root's | workspace | 48,896 | 25,946 | 15,176 | 15,248 |
| poly-lsp-mcp proxy, the child's | workspace | 49,412 | 26,520 | 15,372 | 15,880 |
| poly-lsp-mcp daemon, one for both | - | 53,376 | 30,352 | 17,464 | 19,708 |

- **A spawned child costs** its engine, 20.2 MB private (27.6 MB PSS),
  plus 12.2 MB for structure and 15.9 MB for the poly-lsp proxy when they
  are on: about 48 MB private with both.
- **An in-process child costs** 3.2 MB RSS, 2.6 MB PSS in its parent's
  engine, and no server: it uses its parent's structure and proxy.
- **raglit** (`shared`) did not start: it needs `/rag login`, and logging in
  would have reached the person's own raglit daemon. It is one connection
  in dund, so 0 per child by design. Not measured.
- **Defaults.** In an empty DUN_HOME every built-in is off (unset global
  is off), so a child starts no MCP process. poly-lsp-mcp and raglit are
  not on this box's PATH; a dev build fetches no pinned copy
  (`EnsureCommand` fetches on a release build only).
- **PSS splits shared file pages** among the processes mapping the same
  binary (five dun processes were up), so private and anon are the better
  per-child figures. The review's ~18 MB is close to the engine's anon
  (19.7 MB), not its PSS.

What it means for 6c: keying by tree saves the poly-lsp proxy (a child in
its parent's tree uses the parent's: ~16 MB private a child). structure
stays per session: it checks that session's plan file. So `tree` is worth
it for workspace-keyed servers, and buys nothing for structure.

**After 6c** (2026-12-28, the 6c tree, the same harness: a root, two
`agent run --brief` children, stub model, poly-lsp-mcp v0.5.5 on, load
~81). Before, the two children ran in the root's engine: root engine 28.6
MB private (19.6 MB with no children: ~4.5 MB private, 2.6 MB PSS a child),
no process of their own. Now each child is a session:

| a child's | private | PSS |
|---|---|---|
| engine | 17.7-18.0 MB | 25.7-26.1 MB |
| structure | 12.3-13.4 MB | 17.7-18.8 MB |

A brief's child costs ~30 MB private, ~44 MB PSS, against ~4.5 MB private
in-process. The poly-lsp proxy, then one in dund for the tree (15.4 MB
private, 31.5 MB PSS), is gone with poly-lsp-mcp (2026-12-28,
decisions.md "poly-lsp-mcp removed"); the readings above keep its rows as
measured.

## Inventory

Sites are under internal/harness/; func is the enclosing function.

### grant (21)

| site | func | check | what it does | why |
|---|---|---|---|---|
| agentlimits.go:558 | spawnGated | `h.parent != nil` | spawnGated: depth refusal before the agents.max gate | may-spawn |
| agents.go:59 | agentRunBrief | `h.parent != nil` | agentRunBrief: depth refusal | may-spawn |
| artifactchat.go:48 | StartArtifactChat | `h.parent != nil` | refuses an artifact chat from a child | may-spawn |
| conduct.go:398 | conductOn | `h.parent != nil` | conductOn: conduct never on in a child | may-spawn; the conductor itself is 6d (events or frozen) |
| conduct.go:653 | agentRunWith | `h.parent != nil` | agentRunWith: depth refusal for `agent run --step` | may-spawn |
| discuss.go:64 | Discuss | `h.parent != nil` | Discuss refused in a child | may-spawn |
| discussitem.go:70 | DiscussItem | `h.parent != nil` | DiscussItem refused in a child | may-spawn |
| discussreview.go:42 | DiscussReview | `h.parent != nil` | refuses a review discussion from a child | may-spawn; find-or-spawn by subject (6e) |
| discussyours.go:48 | DiscussYours | `h.parent != nil` | DiscussYours refused in a child | may-spawn |
| editorfs.go:241 | editorFSCall | `h.parent != nil` | calls the root's client editor FS | data policy: the spawner's client FS is granted or not |
| editorfs.go:49 | editorFSOn | `h.parent != nil` | editorFSOn: the root's client editor FS | data policy: the spawner's client FS is granted or not |
| fileaccess.go:155 | fileAsk | `isChild()` | fileAsk: a child's outside-path ask goes to the root's Ask | data policy: paths the spawner granted; else asked in its own session |
| fileaccess.go:159 | fileAsk | another receiver | fileAsk: a child's outside-path ask goes to the root's Ask, the root walk | data policy: paths the spawner granted; else asked in its own session |
| interpret.go:132 | handOver | `isChild()` | handOver (discuss --say) refused in a child | may-spawn (find-or-spawn) |
| loopfire.go:51 | LoopFire | `h.parent != nil` | refuses a plan loop fire in a child | may-spawn (a fire starts children) |
| mcpxscope.go:26 | MCPScope | `h.parent != nil` | refuses a child's /mcp scope change (add, remove, on, off): "a sub-agent does not change its session's servers" | the MCP server ids are the grant's; dund refuses a change past them |
| outbox.go:33 | outboxSection | `isChild()` | outboxSection: the child's outbox line | outbox |
| planspawn.go:244 | delegateSpawn | `isChild()` | delegate: spawn refused in a child | may-spawn |
| planspawn.go:99 | planSpawn | `isChild()` | planSpawn refused in a child | may-spawn |
| servers_share.go:184 | childOwn | another receiver | childOwn: an isolated child resolves the root's server list in its tree | the child's server list is the grant's |
| subagent.go:903 | spawnAgentFor | `h.parent != nil` | spawnAgentFor: depth refusal | may-spawn |

### has-a-spawner (34)

| site | func | check | what it does | why |
|---|---|---|---|---|
| deadline.go:84 | deadlineWindow | `isChild()` | deadlineWindow: a child's deadline is the one its parent gave | dund sends the spawner's deadline at start |
| discuss.go:359 | reviseToParent | `h.parent == nil` | reviseToParent | may-spawn |
| discussitem.go:248 | withItemGuard | `h.parent == nil` | withItemGuard: an item discussion's file guard | subject (6e) |
| discussyours.go:175 | yoursSuggest | `h.parent == nil` | yoursSuggest: a Your-ask discussion's only | subject (6e) |
| fold.go:431 | noteAsk | `isChild()` | noteAsk: no ask to protect in a child | its brief is pinned |
| harness.go:1315 | Start | `isChild()` | PinFirstUser for a child | its brief is pinned |
| interpret.go:71 | interpret | `isChild()` | interpret: a discussion's own chat only | subject (6e) |
| memoryctl.go:111 | standing | `isChild()` | no standing memory block in a child | brief only |
| memoryctl.go:265 | askWhere | `isChild()` | no "where to save" question from a child | its "user" is its spawner |
| memoryctl.go:70 | recall | `isChild()` | no recall in a child | brief only (Carl 2026-12-17) |
| memoryctl.go:89 | memoryLine | `isChild()` | the child's memory prompt line | brief only |
| memtrigger.go:30 | checkMemoryTriggers | `isChild()` | no memory triggers in a child | its "user" is its spawner |
| profiles.go:212 | watchLines | `isChild()` | watchLines: none in a child | no person watches |
| profiles.go:226 | system | `isChild()` | the child prompt (systemChild) | a spawned session's prompt |
| profiles.go:238 | system | `isChild()` | no workstyle section in a child | its brief's |
| profiles.go:252 | system | `isChild()` | no systemBox in a child | no person oversees |
| profiles.go:266 | system | `isChild()` | systemAlone root only | no person oversees |
| propose.go:165 | proposeHandler | `isChild()` | a discussion's propose revises with its parent | subject and spawner from dund (6e) |
| replyformat.go:20 | formatPromptSystem | `isChild()` | no format prompt in a child | its reader is its spawner |
| revise.go:241 | reviseHandlers | another receiver | a discussion's question revision tells its parent | a settle/notice to SpawnedBy via PeerSend |
| revise.go:257 | reviseHandlers | another receiver | a discussion's proposal revision tells its parent | a settle/notice to SpawnedBy via PeerSend |
| revise.go:291 | reviseHandlers | another receiver | a discussion's withdrawal tells its parent | one-dot: any session withdraws its own children's (MayChange) |
| revise.go:45 | correctable | `isChild()` | correctable: a child's revision is its discussion step's | the subject dund tells at start (6e) |
| rules.go:875 | rulesBlock | `isChild()` | rulesBlock: no rules offer in a child | rules mode from the brief (rulesNotice) |
| sessionctl.go:152 | sessionParent | another receiver | session show: "parent S · root" | SpawnedBy |
| sessionctl.go:156 | sessionParent | another receiver | session show: the parent's row | SpawnedBy |
| settle.go:125 | settleOn | `isChild()` | settleOn false for a child | no person comes back to it |
| skilldrafts.go:83 | skillDraftsDo | `h.parent != nil` | skill drafts review refused in a child | the person's review |
| skill.go:65 | skillHandlers | `h.parent != nil` | skill.drafts listing refused in a child | the person's drafts review is in the person's own sessions |
| taskdriver.go:55 | tdOn | `isChild()` | tdOn false in a child | the workstyle driver is off for a brief's session |
| titleforuser.go:50 | showOn | `isChild()` | no title_for_user parameter for a child | no person watches a spawned session's tool calls live |
| waits.go:60 | inChat | `isChild()` | inChat false for a child | no person in its chat |
| yourasks.go:233 | yourAsksHandlers | `isChild()` | a Your-ask discussion's handler checks the child's subject | the subject dund tells at start (6e) |
| yourasks.go:333 | yourAsksLine | `isChild()` | no Your asks prompt line in a child | not the person's chat |

### delete (87)

| site | func | check | what it does | why |
|---|---|---|---|---|
| advance.go:199 | settlePlan | another receiver | settlePlan root only | its own plan (6d) |
| advance.go:339 | effortNote | `h.parent != nil` | effortNote root only (UI callback) | its own session's client |
| advance.go:375 | effortRefresh | `h.parent != nil` | effortRefresh root only | its own session |
| agentlimits.go:605 | spawnDrain | `h.parent != nil` | spawnDrain: a child has no spawn queue | the queue is dund's (6c) |
| askctl.go:197 | askNodeLink | `isChild()` | askNodeLink nil in a child | ask records with To = SpawnedBy (increment 4) |
| askctl.go:440 | withAsk | `isChild()` | withAsk: no ask interception in a child | ask records with To = SpawnedBy (increment 4) |
| askctl.go:515 | askClient | `isChild()` | askClient: no client ask in a child | ask records with To = SpawnedBy (increment 4) |
| ask.go:91 | autoRound | `isChild()` | autoRound false in a child | its own idle check |
| childid.go:138 | childID | `h.parent == nil` | childID: `S.n` from the parent's id | opaque ids; legacy `S.n` read by one loader |
| childid.go:153 | address | another receiver | subAgent.address | opaque ids; legacy `S.n` read by one loader |
| childid.go:171 | hostedID | another receiver | subAgent.hostedID | opaque ids; legacy `S.n` read by one loader |
| childmon.go:169 | setJobWait | another receiver | setJobWait: a child's job wait updates the parent's agents event | the agents event child list goes (6f); a row per session |
| childmon.go:221 | idleOpenArm | another receiver | idleOpenArm: idle-with-step-open timer for a step's child | settle report via PeerSend (6c); the step's owner is told by dund |
| clearwork.go:43 | ClearItems | `isChild()` | ClearItems root only | its own plan |
| clearwork.go:66 | DropOpenWork | `isChild()` | DropOpenWork root only | its own plan |
| codesearch.go:244 | codeReindex | `isChild()` | codeReindex root only | its own session |
| conduct.go:454 | noteStepRound | `h.parent != nil` | noteStepRound: rounds toward the parent's own step, root only | a child counts its own plan's rounds |
| ctl.go:142 | root | another receiver | root(): walk to the root harness | its own engine |
| ctl.go:154 | start | `h.parent != nil` | ctl start: RoleChild on the root's socket | its own socket |
| ctl.go:170 | start | `h.parent == nil` | person token root only | each session its own |
| ctl.go:193 | close | `h.parent == nil` | ctl close: boost stats root only | its own engine |
| go.go:252 | goNotice | another receiver | goNotice: no "steps can go" notice in a child | a child has its own plan (6d); a plan owner gets it today |
| harness.go:1411 | Start | `isChild()` | session index sync root only | its own engine |
| harness.go:1577 | Close | `isChild()` | trace hub close root only | its own engine |
| harness.go:1582 | Close | `isChild()` | session index wait root only | its own engine |
| idlecheck.go:152 | idleNote | `isChild()` | idle plan push, root only | its own plan |
| import.go:409 | end | `h.parent != nil` | end: plan import end root only | its own plan |
| ledger.go:390 | ledgerAgentNum | `isChild()` | ledgerAgentNum: the child's number in the root's ledger | each engine its own ledger |
| ledger.go:453 | ledgerNote | `isChild()` | ledgerNote: a child's call filed in the root's ledger | each engine its own ledger |
| ledger.go:528 | ledgerJobEnd | `isChild()` | a job's end filed in the root's ledger | each engine its own ledger |
| ledger.go:551 | ledgerAgent | `isChild()` | ledgerAgent: child start and finish in the root's ledger | dund's settle report |
| ledger.go:566 | ledgerBegin | `isChild()` | ledgerBegin: the turn ledger is the root's | each engine its own ledger |
| ledger.go:660 | ledgerEnd | `isChild()` | the root closes the turn ledger | each engine its own ledger |
| mcpctl.go:203 | mcpxOwner | `h.parent != nil` | mcpxOwner: a child's mcpx calls go to the parent's manager | its own manager |
| mcpscope.go:63 | reloadServers | `h.parent != nil` | reloadServers no-op in a child | its own manager |
| msg.go:64 | sendMsg | `isChild()` | sendMsg: the child's number on a message | its session id is its address |
| parentfirst.go:28 | childTarget | `isChild()` | childTarget: a child's ask goes to its parent as a notice | ask records with To = SpawnedBy, as plan owners (increment 4) |
| parentfirst.go:80 | answerHandler | `isChild()` | dunctl answer refused in a child | a child may answer its own children's asks |
| planfile.go:205 | planGoal | `h.parent != nil` | planGoal root only | its own plan |
| plangate.go:15 | planGateSection | `isChild()` | no plan gate section in a child's prompt | a child has its own plan (6d) |
| plan.go:161 | planChanged | `h.parent == nil` | planChanged: boxSync root only | its own plan's boxes |
| plan.go:225 | planTurnLine | `isChild()` | planTurnLine root only | its own plan |
| plan.go:415 | planAutoArchive | `isChild()` | planAutoArchive root only | its own plan |
| plan.go:660 | ReleaseOnView | `isChild()` | ReleaseOnView root only | its own plan |
| planguard.go:24 | writer | `h.parent != nil` | writer: a child edits only its own step's details | its own plan; the parent's by MayChange |
| planspawn.go:380 | ownerSection | `isChild()` | ownerSection root only | a child is a spawned session: the owner section applies |
| planspawn.go:395 | askOwner | `isChild()` | askOwner root only | a child is a spawned session: the owner section applies |
| planspawn.go:438 | planOwnerCheck | `isChild()` | planOwnerCheck root only | a child is a spawned session: the owner section applies |
| planspawn.go:462 | PlanOwnerStopped | `isChild()` | PlanOwnerStopped root only | a child is a spawned session: the owner section applies |
| planverbs.go:72 | Refuse | `isChild()` | close of a step reads the ask record, root only | a child closes steps of its own plan, as a plan owner does |
| raglitauth.go:188 | ragRoot | `h.parent != nil` | ragRoot: a child's raglit key, branch, ledger and touched set are the root's | its own session; a shared branch, if wanted, by dund's tree key |
| replay.go:142 | pendingWrapAsk | `isChild()` | pendingWrapAsk root only | its own session file |
| replay.go:230 | PendingReplay | `isChild()` | PendingReplay root only | its own session file |
| revise.go:275 | reviseHandlers | `isChild()` | withdraw a child's proposal: root only | one-dot: any session withdraws its own children's (MayChange) |
| roundstats.go:735 | noteRoundEvent | another receiver | noteRoundEvent: walk to the root | its own engine |
| serverrestart.go:83 | restartOwner | another receiver | restartOwner: walk to the root's manager | its own manager |
| servers_runtime.go:708 | startServer | `h.parent == nil` | catalog discovery skipped in a child | its own manager |
| servers_share.go:144 | agentPath | `h.parent == nil` | agentPath: "2", "2.1" for the in-process child | opaque ids; dund's key is the session id |
| servers_share.go:40 | sharedInstance | `h.parent == nil` | sharedInstance: `agent` instance goes through the gateway only for a child | dund keys by tree or agent from SpawnedBy (6c) |
| sessionbudget.go:75 | budgetLoad | `isChild()` | budget file read root only | its own file; the subtree sum is dund's (6c) |
| sessionbudget.go:89 | budgetLoad | `isChild()` | deadline restored root only | its own file |
| sessionctl.go:134 | sessionShow | `isChild()` | session show counts sub-agents, root only | dund's rows by SpawnedBy |
| sessionctl.go:65 | selfAgent | `h.parent == nil` | selfAgent: find h in its parent's agent list | dund's row |
| skillextract.go:209 | skillStepsDone | another receiver | skillStepsDone root only | each session extracts its own |
| skillextract.go:251 | skillAfterTurn | `h.parent != nil` | skillAfterTurn root only | each session extracts its own |
| subagent.go:1433 | owed | another receiver | owed: plan nodes a child has not published | its own plan |
| subagent.go:1478 | tellInput | another receiver | tellInput: echo a tell on the hosted session | its own engine |
| subagent.go:1576 | quit | another receiver | quit: release the child's plan claims | cascade rule (6c) |
| subagent.go:1666 | restoreAgents | `isChild()` | restoreAgents: release orphan claims, root only | dund restarts each session |
| subagent.go:1943 | isChild | `isChild()` | isChild itself | 6g |
| subagent.go:449 | settleThen | another receiver | settleThen: child outcome into the root's ledger | settle report via PeerSend (6c) |
| tiers.go:188 | retry | `isChild()` | retry ask names "Sub-agent 2.1's side call" | its own session's ask |
| timings.go:117 | beginTurnClock | `isChild()` | beginTurnClock root only | its own turns |
| toolend.go:172 | endOrphan | `isChild()` | endOrphan root only | its own store |
| tools.go:397 | withWatch | `h.parent != nil` | withWatch: a child's bash counted on the root's plan check | its own plan |
| tools.go:416 | withWatch | `h.parent == nil` | withWatch: child's plan check is planCheckChild | its own plan |
| turn.go:159 | clientNames | `isChild()` | clientNames: a child's ask is bash | ask records (increment 4) |
| turn.go:374 | prepare | `h.parent == nil` | plan check at turn start, root only | its own plan |
| turn.go:476 | tellOrphanEnd | `isChild()` | tellOrphanEnd names ask_user, root only | its own client |
| until.go:135 | untilSave | `isChild()` | untilSave root only | its own session file |
| until.go:173 | untilResume | `isChild()` | untilResume root only | its own session file |
| until.go:196 | untilWrapAsk | `isChild()` | untilWrapAsk root only | its own session file |
| until.go:272 | untilTurnBegin | `isChild()` | untilTurnBegin root only | its own session file |
| until.go:306 | untilTurnEnd | `isChild()` | untilTurnEnd root only | its own session file |
| until.go:365 | UntilSettled | `isChild()` | UntilSettled root only | its own session file |
| until.go:440 | UntilNext | `isChild()` | UntilNext root only | its own session file |
| xneeds.go:49 | planRefs | `isChild()` | planRefs: a child uses the root's cross-plan refs | its own peer link to dund |

