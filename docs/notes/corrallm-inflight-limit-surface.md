# Note: corrallm's exact HTTP surface for editing a model's in-flight limit

Base: corrallm main@56c98d9f (read 2026-11-25), dun main@8d7d0f354.
For: the TUI `/provider` work — show each model's in-flight limit/count/spend
vs budget, edit the in-flight limit, and show corrallm's refusal reason.

A prior claim (graph, s_1m8ae0rek1vc629v6eezz9) pinned this to corrallm@374f66cf.
The route names and JSON fields were re-verified at the current tip and are
unchanged; line numbers were re-read and match. The one thing that was wrong in
the prior record — and the one the TUI parser must not copy — is the huma error
envelope, settled here from the module cache (below, §4).

## 1. The write endpoint

The in-flight limit is `Model.MaxConcurrent` (= `Model.Slots()`); there is no
dedicated in-flight-only route. Editing it is the model upsert.

- `PUT /api/v1/config/models/{name}`, OperationID `upsertModel`
  (internal/api/gateway.go:804-811), handler `UpsertModel`
  (internal/api/configedit.go:102).
- It is a **merge, not a replace**: for an existing model the handler runs
  `m = applySpec(prev, m)` (configedit.go:129; `applySpec` at configedit.go:353),
  which overlays only the ModelSpec-owned fields (Cmd, Server, Proxy, Upstream,
  Type, Quality, MaxConcurrent, MaxTokens, Persistent, Disabled, RAMUsage, Notes,
  Sticky, …) and keeps the rest. A save is PATCH-like: send `maxConcurrent` plus
  anything else you are changing, and the fields you omit survive.
- It **persists and live-reloads**: `mutateConfig` (configedit.go:22-35) applies
  the edit to a copy of the live config, validates it (a bad config 400s before
  anything is written), then `h.Reload()`. The scheduler picks up the new
  `Slots()` on reload.

### Request body

`ModelSpec` (configedit.go:39-58). The limit field:

```go
MaxConcurrent int `json:"maxConcurrent" doc:"Admission slots."`   // configedit.go:50
```

Other ModelSpec fields the TUI must not clobber on a merge-save: Name, Cmd,
Server, Proxy, Upstream, Type, Quality (float64), MaxTokens (int), Persistent,
Disabled (bool), StickyTTL / StickyIdleUnload / StickyEvictCost (string),
RAMUsage (map[string]string), Notes (string).

**There is no min/max bound on `maxConcurrent` at the API layer.**
`specToModel` (configedit.go:305-341) copies it straight into `config.Model`
with no range check and no huma `required`/range tag. The only constraints
elsewhere: `config.Model.Slots()` treats `MaxConcurrent > 0` as the value with a
default of 1 (internal/config/config.go:1703), and the *provider-level* schema
rejects `< 0` (config.go:2969) — that is the provider path, not this per-model
PUT. So a negative per-model value is not refused by `UpsertModel` itself; it
would flow into config and be caught only if the generic config `Load` inside
`mutateConfig` rejects it (→ 400). Practical guidance for the TUI: validate
`>= 1` locally before sending, since corrallm will not.

## 2. Success

`ConfigMutationOutput` (configedit.go:84-89):

```json
{"ok": true, "message": "model <name> saved"}
```

## 3. Reading the current value and the live count

- **Current limit** — `GET /api/v1/config/models/{name}/spec`, OperationID
  `modelSpec` (gateway.go:813-819), handler `GetModelSpec`
  (configedit.go:415). Output `ModelSpecOutput` (configedit.go:~395-405):
  `{spec: ModelSpec, advanced: [string], exists: bool}`. `maxConcurrent` is in
  `spec`. **A model that does not exist returns 200 with `exists: false` and an
  empty spec, not a 404** (configedit.go:427-430) — the TUI must key off
  `exists`, not the status code.
- **Live in-flight count per model** — `GET /api/v1/utilization/slot-load`,
  OperationID `slotLoad` (gateway.go:190-194), `SlotLoadRow`
  (internal/api/slotload.go:~66-78): `{model, slots, slotsSource
  ("scheduler"|"config"|"backend"), busy, waiting, windows:[…], …}`. `slots`
  is the capacity (what you are editing), `busy`/`waiting` are the live
  in-flight and queued counts the view wants to show next to it.
  `SlotLoadOutput` (slotload.go:~80-84) = `{asOfMs, models:[SlotLoadRow],
  total: SlotLoadRow}`.

## 4. The four refusal cases — the TUI parser must handle all of them

This is the part that was mis-recorded before and the part the
refusal-display subtask (st_1m82tbrz408wm1wtekm8v5) is built on. The refusals
are **heterogeneous**: two are hand-written raw JSON in `internal/auth`, two
are huma's `ErrorModel`. The human-readable message lives in a **different
field** depending on which one fired.

| Case | Status | Body (exact) | Human message field |
|------|--------|--------------|---------------------|
| No / bad token | 401 | `{"error":{"type":"auth","message":"admin token required"}}` + `WWW-Authenticate: Bearer realm="corrallm"` | `error.message` |
| Viewer / non-admin on a write | 403 | `{"error":"read-only access"}` | `error` (flat string) |
| Bad config (incl. "a model needs a name") | 400 | huma `ErrorModel` (below) | `detail` |
| Model owned by an extension | 409 | huma `ErrorModel` (below) | `detail` |

The 401 body (auth.go:131-133) and the 403 read-only body (role.go:120-124,
`denyReadOnly`) are hand-written, so their shapes are exactly as quoted. The
400 (`huma.Error400BadRequest`, configedit.go:29 / :104) and 409
(`huma.Error409Conflict`, configedit.go:124-126) go through huma's
`ErrorModel`. (A separate `requireAdmin` at internal/api/access.go:24-29 also
403s via huma with `detail: "admin only"` — same huma shape, worth parsing
alongside the read-only one.)

### The huma `ErrorModel` envelope — settled from the module cache

corrallm pins `github.com/danielgtaylor/huma/v2 v2.39.1` (go.mod:10). The
envelope was read from huma v2.41.0 (dun's pin, go.mod:20), `NewError`
(error.go:255-263) and `ErrorModel` (error.go:~60-90):

```go
return &ErrorModel{
    Status: status,
    Title:  http.StatusText(status),
    Detail: msg,
    Errors: details,
}
```

`ErrorModel`'s fields are all `omitempty`, and **`Type` is left zero** — so it
is **omitted from the JSON**. Concretely:

- 400: `{"title":"Bad Request","status":400,"detail":"a model needs a name"}`
- 409: `{"title":"Conflict","status":409,"detail":"\"m1\" is provided by extension \"ext1\" — edit the extension instead"}`

Two corrections to the prior record and to the researcher's first-pass guess:

1. **The `type` field is NOT present** in the huma response. It is
   `json:"type,omitempty"` and `NewError` never sets it. (huma's own docs and a
   from-memory guess cite a `https://errors.huma.dev/<status>/<name>` type URI;
   that is not what v2.39–2.41 emits for these `ErrorNNN(detail)` calls.)
2. The human message is in **`detail`**, not a `message` field. (`ErrorDetail`
   — the per-item objects in the optional `errors` array — uses `message`;
   the top-level occurrence text uses `detail`.)

Stability: the `ErrorModel` shape and `NewError` are unchanged in the
2.39.1→2.41.0 range for these calls (no field renames; `Type` has been
`omitempty` throughout). If you want the byte-exact v2.39.1 output, run
`json.Marshal(huma.Error400BadRequest("x"))` against corrallm's pin — the
field names will not change, only the (already-omitted) `type` value could.

**Parser rule for the TUI:** on a refusal, read `detail` first; if absent, read
`error.message`; if absent, read `error` (if it is a string). That covers all
four cases and the huma `admin only` 403.

## 5. Spend / budget surface (feeds the `/provider` view, not the edit)

- **Per-model spend vs budget** — `GET /api/v1/quota`, OperationID
  `quotaLedger` (gateway.go:334-339), handler `QuotaLedger`
  (internal/api/quota.go:163-205). Buckets carry `limit / remaining /
  resetsIn` (QuotaBucketView, quota.go:18-31), which is the "spend vs budget
  and budget reset time" the view wants.
- **The source is the upstream `X-Ratelimit-*` headers, not a corrallm
  config field.** There is **no `self.windows` field** on the model/provider
  config (the config's budget is a flat `limits: [Limit]` list,
  internal/config/limit.go:31). `Ledger.ObserveResponse` (internal/quota/ledger.go:524)
  is a **no-op** when the response has no `X-Ratelimit-Limit-Requests` /
  `-Tokens` headers, is not a 429, and is not a counter-mode backend
  (ledger.go:533-537); buckets are filled from `X-Ratelimit-Limit-*` /
  `Remaining-*` / `Reset-*` (ledger.go:876-891). A backend = one model = one
  key (ledger.go:9-11), so the ledger is keyed per served model.
- **Consequence for a header-driven backend (resolves the open question):**
  corrallm **does** expose spend/budget for it *as long as the provider sends
  `X-Ratelimit-*` headers* — `QuotaLedger` lists every entry in
  `Proxy.QuotaSnapshot()` (quota.go:182), which is "empty until a remote
  backend has been called" (internal/proxy/proxy.go:438-443). So the answer to
  "does `/provider` show spend for a header-driven model" is **yes when the
  model has been called and the backend emits the headers**; it is absent
  (no entry) only when the model has never been called, and for a genuinely
  headerless local backend (llama.cpp with no rate-limit headers and no
  declared counter) there is no entry at all. The TUI should render "no
  budget reported" for the empty case rather than 0.

## Provenance

- corrallm main@56c98d9f9a4e34dcfb6e138a896a08f8f243b06b:
  internal/api/gateway.go:804-819 (upsertModel, modelSpec), :190-194
  (slotLoad), :334-339 (quota); internal/api/configedit.go:22-35, :50, :84-89,
  :102, :118, :121-126, :305-341, :353, :415, :427-430;
  internal/auth/auth.go:21, :89-134; internal/auth/role.go:62-115, :120-124;
  internal/api/access.go:24-29; internal/api/slotload.go:~66-84;
  internal/api/quota.go:18-55, :163-205; internal/quota/ledger.go:9-11,
  :524-560, :876-891; internal/proxy/proxy.go:438-443;
  internal/config/config.go:1703, :2969; internal/config/limit.go:31;
  go.mod:10.
- huma envelope read directly from the module cache:
  github.com/danielgtaylor/huma/v2@v2.41.0 (dun go.mod:20)
  error.go:255-263 (NewError), :~60-90 (ErrorModel), :306-309
  (Error403Forbidden), :338-341 (Error409Conflict).
- dun side (why the edit sends the operator's key and must surface 401/403):
  internal/dunconfig/config.go:304, :432 (one opaque `Key` per provider),
  :543 (`Authorization: Bearer <key>`).
