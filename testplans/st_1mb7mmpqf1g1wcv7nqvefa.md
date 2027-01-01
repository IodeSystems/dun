# Test plan: st_1mb7mmpqf1g1wcv7nqvefa

Frozen disposition table accounts for all 14 re-enumerated rows and states that no state was changed.

```sh inputs=docs/notes/standing-order-holds-dun-2026-12-31.md
set -e
f=docs/notes/standing-order-holds-dun-2026-12-31.md
grep -q st_1m7jc2p57b5d74knzgj1xb "$f"
grep -q st_1m9g0kpm7d78v33djkedsp "$f"
grep -q st_1m9vas9a0c873r82hzdp21 "$f"
grep -q st_1ma1170vva1b7hyrehddt3 "$f"
grep -q st_1ma1v539s6c1d61x8m5d3x "$f"
grep -q st_1maa6j0kpfvy8f7k3kejs3 "$f"
grep -q st_1m7jc2p0p4x57mej6e0q14 "$f"
grep -q st_1m84snvbwe9m21w7m1wkww "$f"
grep -q st_1m8ey9spq7rddakwspmfab "$f"
grep -q st_1m9vbst9wcdgm5s1fsbh31 "$f"
grep -q st_1m9mz63tf4tp8gjrm33p5j "$f"
grep -q st_1ma9ws8dr27d990c3ky301 "$f"
grep -q st_1ma108jrs3ws90svk53rf7 "$f"
grep -q st_1m7s54dqf0gjgtpa4cc9hn "$f"
grep -q "No state changed" "$f"
grep -q "951h15m0s" "$f"
echo "all 14 rows present"
```

Corrections from review: the automation-off order is quoted with its issuing `automation.off` event (seq 7136865) and its superseding `automation.on` event (seq 9057764), the six latest `dispatch.held` records are stated to predate the turn-on with none following it, and the surfaces row carries its `dispatch.held` hold-age record (seq 9074750, 339h31m0s) instead of a gap note. The old "no issuing event isolated" / "still standing" / "not separately extracted" claims must be absent.

```sh inputs=docs/notes/standing-order-holds-dun-2026-12-31.md
set -e
f=docs/notes/standing-order-holds-dun-2026-12-31.md
grep -q "automation.off" "$f"
grep -q "seq 7136865" "$f"
grep -q "2026-12-23 08:10:39.482583 -0800 PST" "$f"
grep -q "dun product redesign in" "$f"
grep -q "docs/product.md (Carl 2026-12-23); work moves to its phases" "$f"
grep -q "kinds=\[sprint lane rfx dispatch\]" "$f"
grep -q "automation.on" "$f"
grep -q "seq 9057764" "$f"
grep -q "2026-12-30 23:24:45.693945 -0800 PST" "$f"
grep -q "9037550-9037588" "$f"
grep -q "predate the .automation.on." "$f"
grep -q "no" "$f"
grep -q "dispatch.held. for any of the six follows seq 9057764" "$f"
grep -q "seq 9074750" "$f"
grep -q "2026-12-31 00:27:34.761074 -0800 PST" "$f"
grep -q "339h31m0s" "$f"
grep -q "parked by" "$f"
grep -q "s_1mb5ft3ae8htgzdn7va7vw at 2026-12-31T07:29:48Z (capability)" "$f"
! grep -q "No separate original issuing event was isolated" "$f"
! grep -q "Verified as still standing" "$f"
! grep -q "not separately extracted" "$f"
! grep -q "leave open rows held" "$f"
echo "automation-off history and surfaces hold age present, stale claims absent"
```
