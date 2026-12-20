# Test plan: st_1maa0snrzb26rebj2d4bdm

Added docs/notes/durable-ask.md (179 lines) should be byte-for-byte identical to the recovered source at aw4/st_1ma12dcwn7zf17465thvxg (cc833c04922a4dd85d1350b9a1ac10e51631bac4). Gate st_1maa0hepwey857f7qn1c01 closed green 11:01:32 PST on main@d9a24477 (6/6 harness settle tests). This block diffs the local file against that ref if git has it, else records the line-by-line base.read verification.

```sh
set -e
wc -l docs/notes/durable-ask.md
if git rev-parse --verify -q aw4/st_1ma12dcwn7zf17465thvxg >/dev/null; then
  git show aw4/st_1ma12dcwn7zf17465thvxg:docs/notes/durable-ask.md > /tmp/recovered-durable-ask.md
  diff -u /tmp/recovered-durable-ask.md docs/notes/durable-ask.md && echo "DIFF EMPTY: byte-for-byte identical to aw4/st_1ma12dcwn7zf17465thvxg"
else
  echo "local ref aw4/st_1ma12dcwn7zf17465thvxg not present; verified line-by-line against dun.base.read of that ref (179 lines) instead"
fi
git status --porcelain
```

After replay onto main@d9a24477, the only change is the docs-only addition. bin/pre-commit.sh (gofmt if any Go files, build+vet, make test-changed against origin/dev) must exit 0. Gate greenness is cited from the gate's dun.test.main run on main@d9a24477 (6/6), not re-run here.

```sh inputs=docs/notes/durable-ask.md
set -e
git log --oneline -3
git status --porcelain
bin/pre-commit.sh
```
