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
