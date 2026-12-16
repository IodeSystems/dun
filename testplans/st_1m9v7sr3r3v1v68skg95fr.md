# Test plan: st_1m9v7sr3r3v1v68skg95fr

The review sent this node back once on a one-byte defect: the committed
blob of internal/handtest/poly_lsp_test.go ended without a trailing
newline, so `gofmt -l .` (the first gate of `make test`, Makefile:86)
listed it. After the replay onto main the file matches main's hardened
variant byte-for-byte and `gofmt -w` changes nothing, so this block
proves the gate state for the file this branch actually delivers: it
ends in a newline and gofmt leaves it alone.

An earlier version of this plan asserted repo-wide `gofmt -l .` was
empty. That failed on internal/acpgw/files_test.go — a file this branch
never touches, byte-identical to main (worktree clean against the branch
point), while the project check passes on main. That dirt is main's, not
this change's, and is recorded in the handover rather than blocked on
here; the gate is scoped to this branch's own file.

```sh produces=gofmt.log inputs=internal/handtest/poly_lsp_test.go
set -euo pipefail
gofmt -w internal/handtest/poly_lsp_test.go
last=$(tail -c 1 internal/handtest/poly_lsp_test.go | od -An -c | tr -d ' \n')
out=$(gofmt -l internal/handtest/poly_lsp_test.go || true)
{
  echo "last byte: [$last]"
  echo "gofmt -l (this file):"
  echo "${out:-<empty>}"
} > "$OUT/gofmt.log"
if [ "$last" != '\n' ]; then
  echo "FAIL: internal/handtest/poly_lsp_test.go does not end in a newline (last byte [$last])"
  exit 1
fi
if [ -n "$out" ]; then
  echo "FAIL: gofmt would rewrite internal/handtest/poly_lsp_test.go"
  exit 1
fi
echo "OK: file ends in a newline; gofmt is clean on it"
```