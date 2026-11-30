---
question: What to do when a landing is green in review, green in a solo suite run, but red under concurrent load?
source: this issue i_1m8mvpec160vj03kk4pm55, proposed by s_1m8kyfdja3gzq473k8vy7c (tech_lead) on sprint_dun_95 at 2026-11-29T16:01:54Z
---

**A green-review / green-solo / red-under-load landing is carried to a quiet window — not re-reviewed, not diagnosed on the spot.**

## The rule

The verdict is recognisable at the landing gate, from three conditions plus a
load signature. When all of them are present, the landing is carried to a
quieter box and the gate re-run there; no further review of the diff and no
diagnosis session are spent proving what the conditions already implied.

The three recognition conditions:

1. The change **passed review green** — the review verdict stood.
2. The change is **green in a solo suite run** — the packages it touches pass
   when run alone.
3. The **landing check fails under concurrent load** — the failure appears
   only when the suites run beside each other.

The load signature that identifies condition 3:

- The **two-worktree guard** (`internal/harness/isolation_test.go`) spawns
  suites in a second worktree beside the rest of the run.
- The spawned run surfaces **"no room on disk"** and **"could not resume: no
  engine"** — resource exhaustion, not assertion failures.
- The split is **solo-green vs spawned-red**: the same tests pass in a solo
  run and fail only in the spawned, concurrent one.

If the failing output does not carry that signature, it is not a load flake
and the rule does not apply: that is a real failure and gets its normal
treatment.

## The evidence: sprint_dun_95

Sprint_dun_95's pin-then-fix note node `st_1m8f080t88d7a2gex5pszk` cost one
landing gate plus a 29-minute diagnosis session
(`s_1m8kn68x5dr2b4d37n069x`, paused mid-turn) to establish that a
first-pass-green change was fine: 30 dund failures in one second in the
spawned run — "no room on disk" / "could not resume: no engine" — while the
solo runs were green (`internal/dund` 158/158, `cmd/dun` 245/245). The stream
returned to backlog on that one cycle. The diagnosis arrived at the correct
answer by the wrong path: all three conditions were already visible at the
landing gate, so the cost was a session spent proving what the conditions
already implied.

## Applying it

At a landing check that fails under load:

1. **Recognise the three conditions at the landing gate**: review verdict
   green, solo suite run green, landing check red.
2. **Confirm the load signature rather than the diff**: the two-worktree
   guard's spawned run shows "no room on disk" / "could not resume: no
   engine", and the failing tests pass solo.
3. **Carry the landing to a quiet window**: re-run the gate on a quieter box.
   Do not re-review the change. Do not open a diagnosis session on the spot.

Layering with the older load-sensitive-test fixes:
`i_1m3z9j6f4b543gsbm19mc7` and `i_1m4atj9a09t1dvqjqks5md` make specific tests
tolerant of load — that layer fixes the tests. This note is the verdict policy
around them: what to do when a landing flakes under load even so. The test
fixes reduce how often the signature appears; this rule decides the moment it
appears anyway.
