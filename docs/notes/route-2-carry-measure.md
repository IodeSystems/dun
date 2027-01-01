# Route 2 carry measure: main@721b293ca vs dun-isolation-adapt@8a89e667

Research for st_1mb77xn642phm03fze5t2x. Carry set only:
internal/oauth/{mcpoauth.go,spec.go,mcpoauth_test.go},
internal/oauth/oauthtest/oauthtest.go,
internal/harness/{mcp.go,servers_share.go,servers_oauth.go},
cmd/dun/mcponeshot.go, docs/mcp-and-tools.md.

Method: read each file on main (no ref) and on the branch
(`dun.base.read`/`dun.base.grep`, ref=8a89e667), function lists and
the guard/discovery hunks in full. Line counts main/branch:
spec.go 55/61, mcpoauth.go 1153/986, mcpoauth_test.go 216/284,
oauthtest.go 259/272, harness/mcp.go 151/192,
servers_share.go 148/238, servers_oauth.go 312/331,
mcponeshot.go 193/193, docs/mcp-and-tools.md 725/743.

Verdict: no file carries verbatim. Main's OAuth guard, login
locking and isolation sharing are newer replacements, not the
branch's versions with different spelling. The branch-only items
below are classified per hunk.

## Superseded by newer main — do not carry

- `Spec.AllowPrivate` (branch spec.go:45-50, `allow_private`),
  `discoveryOpts()` and `isLoopbackURL()` (branch mcpoauth.go:414-438),
  `guardHint()` (branch mcpoauth.go:442-451), and the branch
  `TestOAuth_DiscoveryGuard` (branch mcpoauth_test.go:262-284).
  Main replaces them with per-fetch `reach(configured, fetched)`
  (main mcpoauth.go:530-543), `hostOf()`/`loopback()`
  (main mcpoauth.go:545-560), used at main mcpoauth.go:474, 504, 513,
  and `TestReach` (main internal/oauth/reach_test.go, 9 cases).
  The branch gate is global and opt-in: `AllowPrivate` lets any
  discovery fetch reach any private address. Main allows loopback
  only when configured and fetched hosts are both loopback, and
  private only when the fetched host equals the configured host.
  `TestReach` pins the refusal of `192.168.1.160` -> `192.168.1.161`
  and of a LAN host -> `169.254.169.254`. Carrying the branch gate
  would reopen the pivot main closed: a server's metadata could
  point discovery at another host on the network. `guardHint`'s
  `allow_private` advice is also wrong on main, since no such
  setting exists.
- Login structure. Branch `Login()` (branch mcpoauth.go:509) runs
  the whole flow under `loginMu` only. Main splits it into
  `Login()` -> `login()` (main mcpoauth.go:619-662, token-file lock,
  `ifNeeded`/`settle`) -> `loginLocked()` (main mcpoauth.go:664),
  with `lock`/`settle`/`reload`/`onDisk` (main mcpoauth.go:293-370)
  behind `Authorization`/`OnUnauthorized`. Main is a superset;
  carrying the branch flow would drop the cross-process lock.
- Resource fallback. Branch non-issuer discovery returns
  `resourceParam(prm.Resource)` (branch mcpoauth.go:403): empty
  stays empty. Main falls back to `c.url` when `prm.Resource` is
  empty (main mcpoauth.go:523-526). Do not revert main to empty;
  see still-missing test note below.
- Isolation sharing in servers_share.go. Branch
  `agentPath`/`mcpTools`/`mgrFor`/`childOwn` (branch:142-219),
  `InstanceAgent` handling (branch:85-87) and child
  `GatewayNotify` propagation (branch:113-140) are built on the
  old child-agent model. Main's `sharedInstance` uses
  `InstanceShared`/`InstanceTree` keyed by `SpawnedBy`
  (main servers_share.go:37-45). Branch `regainShared` also uses
  `mcpserver.SessionEnded` + `mgrFor(id).StopServer`
  (branch:221-238); main uses an HTTP 404 `*HTTPStatusError`
  plus URL match and `h.mgr.StopServer` (main:135-148).
  Treat the branch child machinery as superseded by main's tree
  model. Open check for the next round: confirm no child-mgr
  routing is needed outside this file; this measure read the
  carry set only.
- docs/mcp-and-tools.md Discovery bullet (branch:328-339) states
  the branch design (`allow_private`, loopback-when-server-is).
  It must not be carried; it describes a setting main removed.
  Main's bullet (main:344-349) omits the guard rules entirely.
  See still-missing docs item.

## Already on main

- All other functions in the carry set are present on main, in
  the same shape, shifted by the hunks above: `Deliver`,
  `refresh`, `Logout`, `Status`, token handling, `oauthtest.World`
  except `PRMResource`, `shareSpec`/`ShareRequestFor`/`unshare`,
  `servers_oauth.go` except `transportHint`, and all of
  `mcponeshot.go` except one line (below).

## Still missing on main

1. Reach rules undocumented. No main doc states loopback-both,
   private-same-host, or link-local refusal.
   Spec: sp_1m9zkfe5rcvamffhf4v0jy (the dependency jump keeps
   every MGH case true). Proof: docs state the rule; the
   behaviour itself is proved by `TestReach` in
   internal/oauth/reach_test.go. This is a docs-only dev task.
2. `transportHint()` (branch servers_oauth.go:303-315) and its
   two uses in `explainStartErr` (plain-http early return and
   fallback). Main `explainStartErr` (main:271-295) returns the
   error with no plain-http hint. Spec: sp_1m7j2d0p8bzc7swc00jkm2
   (OAuth outside the TUI: headless errors must say what to fix).
   Proof: a new test calling `explainStartErr` with a plain-http
   server URL expects the hint text; none exists on either side.
3. Resource test, port-first only. Branch
   `TestOAuth_DiscoveryChecksTheResource` (branch mcpoauth_test.go:222-261)
   and the `World.PRMResource` fixture (branch oauthtest.go:39-41,
   164-177) have no main equivalent in mcpoauth_test.go.
   Do not carry the fixture blind: main's `c.url` resource
   fallback (above) may change what the branch test expects.
   Spec: sp_1m9zkfe5rcvamffhf4v0jy. Proof: port the test onto
   main unchanged, run it, and only then add `PRMResource` if a
   case needs it. If the ported test fails on main's fallback,
   that is a delta to decide, not drift to fix silently.
4. `toolDocs` descriptions in harness/mcp.go (branch:27-54,
   appended in `mcpToolDefs` branch:56-66) and the
   `mcpserver.WithoutBody(err)` wrap in `mcpDispatcher`
   (branch:108+) have no in-file main equivalent. No spec in
   this carry set assigns them. Classification is still-missing
   only in the narrow sense "not in this file on main"; the next
   round must assign a spec or drop them, and must check whether
   main gets the descriptions from agentkit instead. Proof if
   kept: a test that `mcpToolDefs` output carries the doc text
   for a named tool, and one that a dispatcher error has its
   body stripped.
5. `mcponeshot.go` one line: branch wraps the start error with
   `mcpserver.WithoutBody(o.mgr.StartServer(ctx, cfg))`
   (branch:135); main calls it unwrapped. Spec: none of the two
   cleanly; closest is sp_1m7j2d0p8bzc7swc00jkm2 (headless
   one-shot errors). Proof: a test on the start-error path
   expecting the body stripped. Keep only if the next round
   wants that error hygiene; it is not OAuth behaviour.

## Spec conflicts flagged

- None proved against sp_1m9zkfe5rcvamffhf4v0jy or
  sp_1m7j2d0p8bzc7swc00jkm2 as written: neither spec mentions
  private IdPs, `allow_private`, loopback, or error wording.
  The real gap is an unasked question, not a conflict: a
  corporate IdP on a *different* private host than the MCP
  server works on the branch with `allow_private` and is
  refused on main by `reach()`. If MGH needs that, it needs a
  spec delta first; this measure does not create one, and the
  branch version must not be carried to get it.
- The pin-bump piece of the old port is already on main per the
  plan brief (agentkit v0.55.1); it is not in the carry set
  diff and is not re-planned here.

## Input to next planning round

Create one dev subtask per still-missing item that the round
keeps (docs, transportHint, resource test port-first), one
decision for the cross-host private IdP question, and one
assign-or-drop decision for items 4-5. Create no dev subtask
for the superseded list.
