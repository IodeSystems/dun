# Test plan: st_1mb7npz8tfct9e6fv5zc7p

Full-tree notices check: run `make notices` only when `desk/node_modules` is installed. If it is not installed, record that the check was not run rather than claiming a full-tree pass.

```sh produces=out.log
if [ ! -d desk/node_modules ]; then echo "NOT RUN: desk/node_modules is not installed; make notices requires pnpm install --frozen-lockfile in desk/ first. No full-tree pass is claimed." > "$OUT/out.log"; cat "$OUT/out.log"; exit 0; fi
set +e
make notices > "$OUT/out.log" 2>&1
rc=$?
cat "$OUT/out.log"
rm -f THIRD_PARTY_NOTICES.md
exit $rc
```
