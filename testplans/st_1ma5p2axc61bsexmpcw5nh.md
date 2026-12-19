# Test plan: st_1ma5p2axc61bsexmpcw5nh

`bin/pre-commit.sh` on the tree the change lands in: gofmt of the changed Go file, build, vet, and `make test-changed` against origin/dev (which runs the changed package, `internal/acpgw`). It must exit 0; its whole output is the artifact.

```sh produces=precommit.log
set -eu
bin/pre-commit.sh > "$OUT/precommit.log" 2>&1
tail -n 25 "$OUT/precommit.log"
```
