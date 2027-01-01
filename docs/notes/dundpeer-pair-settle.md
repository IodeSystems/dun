# dundpeer pair() settle: TestInflightCap duplicate-link mechanism

source: st_1mb7s9bzh97zvq1a4yffy9 (research, no fix landed)
base: main@28ec7160b

## Question

TestInflightCap (internal/dundpeer/security_test.go) pairs, captures
a Ready link on a only, and fires inflightMax calls on it. The brief
hypothesised a second handshake replaces a's or b's *Link (different
sid/peerSID) between capture and firing, so calls land on a closed or
different link and b's handler never runs all 64.

## Measured

Diagnostic TestDiagInflightSettle (internal/dundpeer/diag_settle_test.go,
removed after the runs below, not a fix) snapshots, on both sides, the *Link
pointer, sid, peerSID, curPath id and pathCount at capture and at the
moment all 64 handlers run, and polls m.Link on both sides during
firing. 30 runs under four busy loops, plus a second 30 after fixing
the poller to use m.Link directly: 60 runs, 0 timeouts, 0 early call
errors, 0 runs in which either side's *Link pointer or its
sid/peerSID pair changed between capture and all-ran. Every capture
after readyLink on BOTH sides showed the two links as mirror images:
a.sid == b.peerSID, a.peerSID == b.sid, identical curPath id,
pathCount == 1 on both, Up and Ready on both. The only m.Link
changes the poller saw were nil / paths=0 transients at the end of
the firing window (a path dropped, link in linger), never a new
*Link with a different sid pair.

A capture with readyLink on a only (first run) showed the real
asymmetry: b's linkOf was nil at that moment. a is Ready when b
answers a's hello; b is Ready only when a answers b's hello. So
pair() + readyLink(a) can return before b is Up, on the SAME sid
pair and the SAME path id.

## Why a duplicate Link does not arise in this test shape

- linkUp replaces a Link only when the new handshake's sid/peerSID
  pair differs from the live link's (manager.go linkUp). sidFor
  returns the stored m.sids[key]; it mints a new id only when none
  is stored, and the pairing handshake records the peer before
  calling sidFor on both sides. A keeper redial therefore reuses
  the pair and attaches a path to the existing Link.
- TestInflightCap sets no candidates. After pairing, a's keeper
  sees only its own Dial Addr (KindTunnel, same rank as the live
  path) and b's keeper sees no dialable candidate, so the keeper
  dials nothing better. There is no second handshake to replace
  anything. A path drop would make the same tunnel candidate
  dialable again, but with the same sid pair: a new path on the
  same Link, with unanswered calls resent by attach.

So the brief's duplicate-Link mechanism is not the mechanism in
this test. The load failure is not proven to be a product defect
either: dispatch runs the handler without waiting for the receiving
link's Ready, and the diagnostic never lost a call. What is proven
is that the test's capture is one-sided.

## The settle observable for the dev subtasks

Name one condition, checked on both sides, before firing:

    readyLink(a) and readyLink(b) both return, then one bounded
    loop (deadline := testwait.Deadline(t), bounding the whole
    loop) of the TestBothDialOneLinkRemains shape:

      1. Poll linkOf on both sides (testwait.Eventually) until
         la and lb are non-nil, pathCount(la) == pathCount(lb)
         == 1, curPath(la) and curPath(lb) are non-nil, their
         ids are equal, and the sid/peerSID pairs are mirror
         images: la.sid == lb.peerSID and la.peerSID == lb.sid.
         Capture la, lb and the two curPath pointers (pa, pb)
         in that poll.
      2. ReqPing on la. A Ping error is fatal, not retried.
      3. Re-check after the Ping, against the captured objects:
         linkOf(a) == la and linkOf(b) == lb,
         pathCount(la) == pathCount(lb) == 1,
         curPath(la) == pa and curPath(lb) == pb (the same
         *path objects, not just the same ids),
         pa.id == pb.id, and the sid/peerSID mirror still
         holds. All hold: settled, stop. Any change: a path
         dropped or a second dial landed during the Ping, so
         the capture is stale; go back to 1 and recapture.

    This is the TestBothDialOneLinkRemains loop shape, with the
    sid/peerSID mirror in place of its kind check. The re-check
    after the Ping is load-bearing: a pre-Ping re-check alone
    cannot see a change that lands while the Ping is in flight,
    which is exactly the race the precedent comments on.

TestInflightCap uses it before firing; the cap proof (64 run, one
past refused with "running here", hello and ping still run) is
unchanged. TestNetworkChangeLosesNoRequest uses it before the
hole drops, so the `l2 == l` assertion after the network change
compares against a link both sides already agreed on.

A settle that only waits for Ready on one side, or for Ready on
both sides separately without the post-Ping re-check, is not
enough: the first run above returned a Ready a while b was not
yet Up, and Ready says nothing about a path that dropped after
capture or during the Ping.
