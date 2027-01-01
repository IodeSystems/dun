# TestLinkCloseFlushesAndCleansUp flake: pinned interleaving

Failure: `lines = []` in 0.02s. linkFlush is 5s, so Close's flush
wait exited early, not on the deadline. The wait exited on
`conn == nil`: `sent >= seq` cannot happen before the lines are
written (see below), and a deadline exit would take 5s.

## Eliminated

- Close before conn registration, and `sent` advanced to `upto`
  before writeLive runs. `d.replay()` returns only after reading
  `link_live`, which is in the burst. `upto` is captured before
  that burst is written, and the test emits only after replay
  returns, so `upto` cannot include the emitted events.
- `writeLines(c, burst)` error. One `Write` carries `link_ok` and
  `link_live`; the test saw `link_live`, so the burst write
  succeeded. The only serve return between conn registration and
  `go l.writeLive(c)` is this error, so serve reached writeLive.
- `input(nil)` returning false. That needs `inDone` closed, which
  only `feed` does: on `stopFeed` (closed by Close after the flush
  wait) or an `inW.Write` error (only `inW.CloseWithError`, also
  after the wait). Either way it needs a Close past the wait, so
  it cannot start the early exit.
- `sc.Scan()` ending in the read loop. That needs `c` closed: the
  test dialer does not close until cleanup, Close closes only
  after the wait, and release closes only when serve returns.

## Forced remainder

`writeLive`'s `writeLines(c, out)` error. On error it closed `c`;
serve's Scan then ended on EOF, the deferred `release` cleared
`conn`, and Close's wait exited with the frames still unsent.

## Fix

Gate on unsent work, not on `closing`: the kill can run before
Close sets `closing`, so a `closing && sent < seq` guard misses
it, and waiting on `sent` alone runs to the deadline with `c`
already closed. Instead, writeLive does not close `c` on a write
error while frames are unsent: it waits on cond for state to
change (`closing`, a new `seq`, or `conn` cleared) and retries
the batch. Close waits on `sent` via cond, ignoring `conn == nil`,
bounded by a deadline broadcast.

Proof: `TestLinkCloseRetriesWriteLiveAfterWriteError` injects one
writeLive write error and requires the lines to still arrive. It
fails with `c.Close()` restored on the error and passes with the
retry. `TestLinkCloseFlushesAndCleansUp` passes at `-count=10`,
and all `TestLink*` tests pass under `-race`.
