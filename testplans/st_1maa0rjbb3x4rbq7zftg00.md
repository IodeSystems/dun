# Test plan: st_1maa0rjbb3x4rbq7zftg00

Dun-side claims in the research note are verified locally: the removal decision names `tools/release-android`, both false narrator claims are still present for the gated docs subtask, no `tools/release-android` or `internal/handtest/device.go` exists on disk, and the note cites the aw4 research base and its still-open items.

```sh inputs=docs/notes/prose-named-base-surface-recheck.md,docs/notes/hand-test-tooling.md,docs/decisions.md
set -e
echo "== removal decision names tools/release-android =="
grep -n "tools/release-android" docs/decisions.md
echo "== false narrator claims still present (docs subtask has work to do) =="
grep -n "built by \`tools/release-android\`, on base" docs/notes/hand-test-tooling.md
grep -n "install the tools/release-android APK" docs/notes/hand-test-tooling.md
echo "== no tools/release-android file on disk =="
test ! -e tools/release-android && echo absent-ok
echo "== internal/handtest has no device.go =="
test ! -e internal/handtest/device.go && echo absent-ok
echo "== research note present, cites both bases and both open-item lists =="
grep -n "main@d6e7dcf6" docs/notes/prose-named-base-surface-recheck.md | head -1
grep -n "Still open" docs/notes/prose-named-base-surface-recheck.md
grep -n "sp_1m74p6ev13b1m11fysm5ed" docs/notes/prose-named-base-surface-recheck.md | head -1
grep -n "sp_1m9ccm3hj82f6jqs6zegpw" docs/notes/prose-named-base-surface-recheck.md | head -1
```

Project pre-commit check (bin/pre-commit.sh: gofmt on changed Go files, build, vet, `make test-changed` against origin/dev) passes on this docs/testplan-only change.

```sh inputs=docs/notes/prose-named-base-surface-recheck.md,testplans/st_1maa0rjbb3x4rbq7zftg00.md
bash bin/pre-commit.sh
```
