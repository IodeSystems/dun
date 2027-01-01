# Dun standing-order holds: frozen disposition table

Research only. No state changed: no row was retired, declined,
re-dispatched, or released, and `aw4 automation` was not run.

Cutoff list: the 14 rows counted as latest `dispatch.held` per subject
for project dun with cause `standing_order` at
2026-12-31T05:31:38-08:00. This table re-enumerates those 14 at
dispatch time. Hold age is taken from the park, decline or escalation
detail inside a `dispatch.held` record, not from the last
`dispatch.held` write: latest writes flap between `released` and
`standing_order`, so a fresh write is not a fresh hold.

## Method and limits

Source for each row: the latest `dispatch.held` record with
aggregate `dispatch_hold` and aggregate_id equal to the subject id,
its last `plan.transitioned` (or a finding of none), and the serving
issue from `plan.created` with its `issue.triaged` outcome. Detail
texts below are quoted only where the investigation quoted them;
other rows give the quoted detail head. Where a detail was not
extracted, the table says so instead of filling it in.

Automation-off order: issued, then turned on. The issuing event
is `automation.off`, aggregate `automation`, aggregate_id `dun`,
seq 7136865, at 2026-12-23 08:10:39.482583 -0800 PST, payload
`kinds=[sprint lane rfx dispatch]`, `why='dun product redesign in
docs/product.md (Carl 2026-12-23); work moves to its phases'`.
The reversal is `automation.on`, aggregate `automation`,
aggregate_id `dun`, seq 9057764, at
2026-12-30 23:24:45.693945 -0800 PST, payload
`kinds=[sprint lane rfx dispatch]`. The six rows' latest
`dispatch.held` records, seq 9037550-9037588 at
2026-12-30 21:43:46 PST, predate the `automation.on`, and no
`dispatch.held` for any of the six follows seq 9057764. The order
therefore ended as on for dispatch: it was issued, then
turned on. The quote inside the six pre-turn-on
`dispatch.held` details records what those details said at the
time, not the current order.

Three claims from the brief are confirmed by events:

- Three automation-off rows are closed: `plan.transitioned`
  in_review -> closed, reviewer, at seq 6561451
  (st_1ma1170vva1b7hyrehddt3), seq 6329107
  (st_1ma1v539s6c1d61x8m5d3x), and seq 6637885
  (st_1maa6j0kpfvy8f7k3kejs3).
- Two rows were sent back by a reviewer: `plan.transitioned`
  in_review -> active, verdict `back_to_active`, reviewer, at
  seq 9202590 (st_1m7jc2p0p4x57mej6e0q14) and seq 9202575
  (st_1ma108jrs3ws90svk53rf7).
- The device and surfaces rows are therefore active, by those
  same two transitions.

All 14 latest `dispatch.held` records still have cause
`standing_order`. A closed or active row can still carry a latest
`standing_order` hold; that record alone does not reopen it.

## Frozen table

Hold ages are the "held ... past the 24h0m0s bound" values inside the
escalated record quoted, at that record's time, not recomputed.

### Automation-off (6)

Disposition for all: the automation-off order was issued at
seq 7136865 and turned on at seq 9057764, so do not leave open
rows held on that order and do not run `aw4 automation on` for
dispatch again. The six latest `dispatch.held` records predate
the turn-on and none follows it; closed rows are stale hold
records only. Do not retire or dispatch on hold age alone.

| Row | Latest dispatch.held | Last plan.transitioned | Serving issue |
|---|---|---|---|
| st_1m7jc2p57b5d74knzgj1xb | seq 9037550, 2026-12-30 21:43:46 PST, held 721h39m0s | seq 3486224, 2026-11-21, draft -> feasible | i_1m5r9bptb887kkat78h8ps, `issue.triaged` seq 5074783, outcome declined |
| st_1m9g0kpm7d78v33djkedsp | seq 9037565, 2026-12-30 21:43:46 PST, held 483h59m0s | seq 4693167, 2026-12-10, draft -> feasible | i_1m9g0ctp94z8nwgnyw7pgb, `issue.triaged` seq 4595986, outcome ops |
| st_1m9vas9a0c873r82hzdp21 | seq 9037572, 2026-12-30 21:43:46 PST, held 353h12m0s | None found; last plan event `plan.proposed` seq 5754537, 2026-12-17 | i_1m9v93mq0a8dnenezf82p6, `issue.triaged` seq 5288484, outcome ops |
| st_1ma1170vva1b7hyrehddt3 | seq 9037573, 2026-12-30 21:43:46 PST, held 250h52m0s | seq 6561451, 2026-12-20, in_review -> closed | Parent plan p_1ma10rz044da6tzxkq5h0w carries a delta only, no issue |
| st_1ma1v539s6c1d61x8m5d3x | seq 9037574, 2026-12-30 21:43:46 PST, held 275h35m0s | seq 6329107, 2026-12-19, in_review -> closed | i_1ma1qf9vxc4de0wp0bd9q8, `issue.triaged` seq 5753620, outcome ops |
| st_1maa6j0kpfvy8f7k3kejs3 | seq 9037588, 2026-12-30 21:43:46 PST, held 244h51m0s | seq 6637885, 2026-12-20, in_review -> closed | Parent plan p_1maa16d491bxtzydnk83z4 carries a delta only, no issue |

### Device row first (1)

Disposition: decision gate only. Surface retire the row, or grant a
role the device/ADB/UI-tap capability, with the park evidence below.
Execute only a decision already recorded; none was recorded in this
research. Do not decline, retire, or change a role definition by
agent action.

| Row | Latest dispatch.held | Hold-age record | Last plan.transitioned | Serving issue |
|---|---|---|---|---|
| st_1m7jc2p0p4x57mej6e0q14 | seq 9202995, 2026-12-31 12:06:16.631932 PST, cause standing_order, detail: "session s_1mb6v5r581bzdvcxe76maw ended at this subject after this pass began: the row is stale" | seq 9074740, 2026-12-31 00:27:34 PST: "escalated: standing_order held 951h15m0s past the 24h0m0s bound (standing_order_age); parked by s_1mb5ft3ae8htgzdn7va7vw at 2026-12-31T07:30:19Z (stale): Deliverable is installing an APK on a physical Android device…" | seq 9202590, 12:03:44, in_review -> active, `back_to_active`, reviewer | i_1m5r9bptb887kkat78h8ps, `issue.triaged` seq 5074783, outcome declined |

The 951h15m0s figure, not 955h, is the value in the quoted record.

### Already-complete residual rows (3)

Disposition: decision gate only. Surface retire vs a person running
`aw4 operator done`; execute only a decision already recorded.
Decline is person-only.

Correction: st_1m9vbst9wcdgm5s1fsbh31's latest detail is a
capability/person-action park, not an already-complete park. It
stays in this group only because the same retire vs person
`aw4 operator done` pair applies.

| Row | Latest dispatch.held | Last plan.transitioned | Serving issue |
|---|---|---|---|
| st_1m84snvbwe9m21w7m1wkww | seq 9214053, 2026-12-31 12:45:27 PST, held 736h38m0s, parked 2026-12-31T19:38:37Z (stale): "Work already complete per issue i_1m7hbg2na532ka6ep3wgsw decline record: of 7 named feasible subtasks, 4 closed…" | seq 3689636, draft -> feasible only | i_1m7hbg2na532ka6ep3wgsw, `issue.triaged` seq 4251667, 2026-11-30, outcome declined |
| st_1m8ey9spq7rddakwspmfab | seq 9214059, 2026-12-31 12:45:27 PST, held 793h8m0s, parked 2026-12-31T19:38:24Z (stale): "Work already done: tech_lead feasible note 2026-11-28 confirmed the 3 feasible per-model limits subtasks…" | seq 4085062, draft -> feasible only | i_1m8a6npdb759rgzm5kwm0w, `issue.triaged` seq 4251646, 2026-11-30, outcome declined |
| st_1m9vbst9wcdgm5s1fsbh31 | seq 9214063, 2026-12-31 12:45:27 PST, held 367h22m0s, parked 2026-12-31T19:38:41Z (capability): "Subtask is a person action (aw4 operator done) no agent role holds…" | None found; last plan event `plan.proposed` seq 5471028 | i_1m9v97kfpexdw2trcyc4zh, `issue.triaged` seq 5648533, 2026-12-16, outcome declined |

### Live capability and person-action rows (3)

Disposition: re-check each park's evidence and route each to its
own park class. None is agent-runnable.

| Row | Latest dispatch.held | Last plan.transitioned | Serving issue |
|---|---|---|---|
| st_1m9mz63tf4tp8gjrm33p5j | seq 9214062, 2026-12-31 12:45:27 PST, held 464h19m0s, parked 2026-12-31T19:38:30Z (capability): "Subtask asks a session to write into the shared GOMODCACHE on the aw4 host, outside any checkout…" | None found; last plan event `plan.operator_action_opened` seq 4902848, 2026-12-12 | i_1m9mz1sjvcgzbf6ektegmr, `issue.triaged` seq 4902538, 2026-12-12, outcome declined |
| st_1ma9ws8dr27d990c3ky301 | seq 9214065, 2026-12-31 12:45:27 PST, held 268h42m0s, parked 2026-12-31T19:38:44Z (capability): "Deliverable is running testplan blocks 17-19 on a landing host that can see /opt…" | seq 6967363, 2026-12-22, feasible -> active | i_1ma7pasxt86ej5mx9fsb6g, `issue.triaged` seq 6327503, outcome ops |
| st_1ma108jrs3ws90svk53rf7 | seq 9202997, 2026-12-31 12:06:16.636078 PST, cause standing_order, detail: "session s_1mb6v5bq722vjb34pt1m1n ended at this subject after this pass began: the row is stale" | seq 9202575, 12:03:40, in_review -> active, `back_to_active`, reviewer; note: "Surfaces row not applied: project_properties dun/test_suite still has no surfaces key…" | i_1m9zrhsda7gvfg2qq6x4zd, `issue.triaged` seq 5648528, 2026-12-16, outcome declined |

Hold-age record for st_1ma108jrs3ws90svk53rf7: `dispatch.held`,
aggregate `dispatch_hold`, aggregate_id
`st_1ma108jrs3ws90svk53rf7`, seq 9074750, at
2026-12-31 00:27:34.761074 -0800 PST, cause `standing_order`,
detail begins: "escalated: standing_order held 339h31m0s past
the 24h0m0s bound (standing_order_age); parked by
s_1mb5ft3ae8htgzdn7va7vw at 2026-12-31T07:29:48Z (capability)…".
The 339h31m0s figure is the value in that quoted record, not a
recomputation from the latest stale record.

### Declined-issue production row (1)

Disposition: decision gate only. No reinstall and no decline
reversal by agent action.

| Row | Latest dispatch.held | Last plan.transitioned | Serving issue |
|---|---|---|---|
| st_1m7s54dqf0gjgtpa4cc9hn | seq 9214051, 2026-12-31 12:45:27 PST, held 876h22m0s, parked 2026-12-31T19:38:19Z (stale): "Residual record of issue i_1m5r9bpjf4dhq7cjgay2rr, triaged declined 2026-12-08 by owner: Zitadel sign-in on the dun box is not being done…" | seq 3826228, 2026-11-25, draft -> feasible only | i_1m5r9bpjf4dhq7cjgay2rr, `issue.triaged` seq 4528299, 2026-12-08 18:49:58 PST, outcome declined, by carl, role person |

## Acceptance check

Every row in the re-enumeration is accounted for above: 6 + 1 + 3 +
3 + 1 = 14. Each group records the automation order history
(issued, then turned on) or a decision gate with class, options
and evidence, or a person action already evidenced. No row
drains by being re-dispatched, and no state was changed in this
research.
