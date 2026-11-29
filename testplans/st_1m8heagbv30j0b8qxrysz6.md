# Research: answer_rfx PM lane tool grant, sprint retro template, event-log derivation

Researcher session: s_1m8hteq4w0q0yxyyh4gktc. All findings verified against the
aw4 checkout (~/local/src/iodesystems/aw4). Line numbers are as of the
researcher's read; they may have shifted since.

## 1. answer_rfx PM lane tool grant

**File:** `internal/command/lane.go:45–59`

`duty` is a three-field struct: `{name, role, done}`. The `duties` map
(line 52) lists every maintenance lane. `AnswerRFX` is at **line 55**
(the plan said :52, which is the map opener):

```go
type duty struct {
    name, role, done string
}

var duties = map[string]duty{
    "CheckIn":       {"check_in", "project_manager", "summary"},
    "RFXReview":     {"rfx_review", "project_manager", "reviewed"},
    "AnswerRFX":     {"answer_rfx", "project_manager", "answered"},
    "AssessReport":  {"assess", "project_manager", "assessed"},
    "BacklogReview": {"backlog_review", "project_manager", "reviewed"},
    "GrowthRound":   {"growth", "project_manager", "growth_round"},
    "ReviewLane":    {"review", "reviewer", "reviewed"},
}
```

**No per-lane tool scoping exists.** The `duty` struct carries only a name,
a role, and a completion trigger. Tool availability is derived purely from
the role's capabilities:

- `internal/roles/roles.go:164` — `func Resolve(role Role, providers []Provider, aliases ...Tool) Toolset`
  builds a `cluster` set from `role.Capabilities`, then admits each
  project-provided tool only where `cluster[tool.Cap()]` is true
  (roles.go:188–193).
- `internal/agent/run.go:605` — `Built.Offered` is documented as "its
  capabilities intersected with the project's, intersected with what has a
  body."

**Consequence:** a tool granted to `project_manager` is available on every
PM lane, including `answer_rfx`. There is no mechanism to scope a tool to
`answer_rfx` only, and the issue does not ask for that.

## 2. Sprint retro template

**File:** `internal/tool/sprintretro.go`

`sprint.read_retrospective` **does not exist** in the aw4 tree. A grep for
the name matches only `home/files/` (issue text, RFXs, prior research
notes) — no Go source defines it. The "closed recently" plan
p_1m8f3zqp36n81xfrpxj620 closed with 0 implementation sessions.

The tools that **do** exist in `sprintRetroTools` (sprintretro.go:22–94):

| Tool | Line |
|---|---|
| `sprint.read_kpis` | :23 |
| `sprint.list_ended` | :38 |
| `sprint.post_retro` | :49 |
| `sprint.propose_followup` | :61 |
| `sprint.post_improvements` | :76 |

### `sprint.read_kpis` — the template to mirror

Tool definition (sprintretro.go:23–34):

```go
{
    Name: "sprint.read_kpis", Evidence: plan.Accepted, Run: sprintReadKPIs,
    Description: "The KPI report of a sprint, computed by code from the event log. " +
        "...",
    Params: []Param{
        {Name: "sprint", Desc: "The sprint id. Defaults to the sprint you are working on.", Required: true},
    },
},
```

Note: **no `Capability` field** on this tool. It relies on the role's
capability set, not a per-tool capability (unlike `logread` tools which set
`Capability: "db.query"`).

Handler (sprintretro.go:95–110):

```go
func sprintReadKPIs(ctx context.Context, c Call) (string, error) {
    if err := needCmds(c, "sprint.read_kpis"); err != nil {
        return "", err
    }
    sprint, err := c.Arg("sprint")
    if err != nil {
        return "", err
    }
    k, err := c.Cmds.SprintRetroKPIs(ctx, sprint, time.Now())
    if err != nil {
        return "", err
    }
    return formatRetroKPIs(k), nil
}
```

Pattern: `needCmds(c, "<tool>")` → `c.Arg("sprint")` →
`c.Cmds.SprintRetroKPIs(ctx, sprint, time.Now())` → format.

## 3. Event-log derivation pattern

### `node.history` — the tool to copy

Tool definition (`internal/tool/logread.go:63–72`):

```go
{
    Name: "node.history", Capability: "db.query", Evidence: plan.Accepted, Run: nodeHistory,
    Description: "What happened to one plan node: when it was created and under " +
        "what, every status move with its verdict, role and reason, every session " +
        "dispatched at it and how each ended, and every landing attempt. plan.read " +
        "(where you hold it) is the tree around the node now; this is its past.",
    Params: []Param{
        {Name: "node", Desc: "The node id. Defaults to the node you are working on."},
    },
},
```

Handler `nodeHistory` (`internal/tool/logread.go:242–300`):
defaults `node` to `c.Node` (:247–249), then calls
`c.Cmds.NodeHistory(ctx, c.Session, id)` at :253.

### `Commands.NodeHistory` — the reader

Signature (`internal/command/typedquery.go:323`):

```go
func (c *Commands) NodeHistory(ctx context.Context, reader, id string) (NodeHistory, int, error) {
```

Reads in **one read-only tx** (`c.readOnly(ctx, reader, func(tx pgx.Tx) error {...})`
at :325):

| Event kind | Line | What it gets |
|---|---|---|
| `plan.created` | :327 | creation, kind, title, parent |
| `plan.transitioned` / `plan.landed` | :344 | moves and landings (split in Go) |
| `plan.written` | :365 | plan prose versions |
| `session_rm` + `session.started` | :399–425 | sessions at the node |

All with `query_hidden` discipline (hidden rows excluded for the reader).

### `SprintAggregate` — the sprint event-log aggregate

The constant is in **`internal/command/sprintsubtasks.go:40`** (the plan
said `sprint.go`; correction):

```go
const SprintAggregate = "sprint"
```

Append sites in `internal/command/sprint.go` (all
`c.append(ctx, events.Event{Aggregate: SprintAggregate, AggregateID: s.ID, ...})`):

| Line | Event kind |
|---|---|
| :309 | `KindSprintDeferralEscalated` |
| :1837 | (sprint state event) |
| :1852 | (sprint state event) |
| :1957 | (sprint state event) |

Read-back (`internal/command/sprint.go:273`):

```go
evs, err := c.log.Aggregate(ctx, SprintAggregate, s.ID, 0)
```

Subtask rows live as plan nodes under the sprint
(`internal/command/sprintsubtasks.go`). A row's STATE is the latest
`plan.transitioned` event on its node (payload `from`/`to`/`verdict`/
`role`/`by`/`reason`).

## Corrections to the plan

| Plan claim | Actual |
|---|---|
| `answer_rfx` at lane.go:52 | lane.go:**55** (:52 is the map opener) |
| `sprint.read_kpis` handler ~lines 100–111 | :95–110 (close) |
| `node.history` handler ~line 228 | :**242** |
| `SprintAggregate` in `sprint.go` | **`sprintsubtasks.go:40`** |
| `sprint.read_retrospective` is the template | **Does not exist**; `sprint.read_kpis` is the template |

All other line numbers and structural claims are confirmed.
