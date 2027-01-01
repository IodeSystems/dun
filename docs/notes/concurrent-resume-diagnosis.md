# TestConcurrentResumeStartsOneEngine: no such session

Research for the fix, not the fix. Base main@0184ef043.
`TestConcurrentResumeStartsOneEngine` (`internal/dund/origin_test.go:91`)
starts four goroutines on one saved id (`20261211-090000`), all as
`alice`, and expects each to return that id, one engine start, one listed
session. The issue reports one caller returning `""` and
`no such session` (2 failures in 600 runs, `-race`, 6 processes in
parallel, `-count=100` each, on 036994f6; not reproduced on an idle box).

## Verdict

Not reproduced at 0184ef043, and the three interleavings the brief names
are each closed by an ordering in the current code. A `no such session`
from `Create` can only come from the `taken` branch of `create`
(`internal/dund/service.go:435`), which needs a session for the id that is
already registered and whose members do not include the caller. In this
test every caller is `alice` and every session for the id is built by one
of those callers with `members: []string{principal}`, so that branch
cannot fire. The remaining risk is a session for the id entering the
registry from outside the four callers (a `CreateNamed` for the same id,
or a registry record loaded at `New`); the dev fix should gate on a
deterministic test that parks the waiters, not on `-count`.

## Measured

At 0184ef043, `TestConcurrentResumeStartsOneEngine` passed:

- 6 processes in parallel, `-race -count=100` each (600 runs): pass.
- `-race -count=10000` in one process: pass.
- `-race -count=2000` under `GOMAXPROCS=1` and under `GOMAXPROCS=2`: pass.
- 6 processes in parallel, `-race -count=100` each, with the full
  `internal/dund` package running under `-race` beside them: pass.

About 18,200 runs, no failure, no data race. The commits named in the
issue (036994f6, df5aaf11) do not resolve in this clone, so whether the
ordering below differed then could not be checked here.

## The only source of the error

`Create` reaches `no such session` (`ErrNoSession`,
`internal/dund/service.go:46`) only at `service.go:435`, in the `taken`
branch of `create`. The other returns on that path are the id itself, a
resume timeout, or `spawnSession`'s engine errors. A temporary `log.Printf`
on that branch, run with the test subset that includes
`TestCreateNamedRefusesATakenID`, fired once, for a `bob` resuming
`alice`'s session `20260101-000000` — the intended cross-principal
refusal. That branch is correct; do not weaken it.

`members` is set only at session construction (`service.go:536` for a
spawned session, `service.go:214` for a loaded record, `clientrun.go:317`,
`planowners.go:165`) and never mutated afterwards. So `taken` plus
`!isMember` for `alice` requires a session for the id built by a
different principal.

## Why the three named interleavings are closed

- **Waiter re-entering before registration.** The owner installs
  `resuming[resume]` and defers `delete` + `close(done)`
  (`service.go:416-428`). The defer runs only after `spawnSession`
  returns, and `spawnSession` registers `s.sessions[n.id]` before it
  returns (`service.go:554`). A waiter wakes on `close(done)` and
  re-enters `create`, where `Get` (`service.go:405`) now finds the
  session. Registration precedes the wake by construction.
- **Taken-but-not-member check.** A caller that locks after
  registration but before the defer sees `taken` and returns the id if
  it is a member (`service.go:430-434`); a caller that locks before
  registration sees `busy` and waits. The check reads the session
  captured under `s.mu`, and members are immutable, so the post-unlock
  `isMember` cannot change its answer.
- **Second owner installed.** The check `!taken && busy == nil` and the
  install happen under one hold of `s.mu` (`service.go:410-428`), and
  the defer's `delete` also takes `s.mu`. Exactly one caller installs;
  the rest wait on its channel.

`createNamed` shares the same map and the same one-hold install
(`service.go:365-380`), so the same argument holds there; its busy path
returns `ErrSessionTaken` instead of waiting, which is its existing
behaviour to preserve.

## Fix shape for the dev subtask

1. Prove the protocol with a deterministic test, not `-count`: a
   spawner that blocks the owner inside `Spawn` until all waiters are
   parked on `resuming`, then releases it; assert all four return the
   id, one spawn, one listed session. The same gate should cover a
   caller arriving after registration but before the defer closes.
2. If a failure still appears, instrument the `taken` branch (owner,
   members, caller) before changing code: by the argument above, the
   session in the map was built by someone other than the caller, so
   the fix belongs in what put it there, not in the refusal.
3. Keep the change in the command/service layer, keep exactly one
   engine start, do not serialise unrelated creates, and preserve the
   taken-session and timeout behaviour, including `createNamed`.
