# Test plan: st_1ma5np2xxfz2vbtbnn1g3b

gofmt and vet on the two files this change touches. The struct field and the
two handlers were edited by hand, so this applies the project's formatting and
shows the tree is clean afterwards.

```sh produces=gofmt.log
set -eu
files="internal/acp/turns.go internal/acp/acp_test.go"
out="$OUT/gofmt.log"
gofmt -d $files > "$out" 2>&1 || true
if [ -s "$out" ]; then
  gofmt -w $files
  echo "gofmt rewrote the files; the diff above is what changed" >> "$out"
fi
echo "listed by gofmt after: $(gofmt -l $files | wc -l)" >> "$out"
go vet ./internal/acp/ >> "$out" 2>&1
echo "vet exit 0" >> "$out"
```

The queue row, both halves of it. `TestQueuedPrompt_AnouncedToTheClientOnce` is
the positive: a message queued while a turn runs is said once, in order, with
dun's id, and its delivery settles that same row.
`TestQueuedPrompt_UnannouncedIsNeverSettled` is the absence: a prompt whose
echo carried no `queued` — so no queued note went out — is settled by no note
at all, however many events name its id. The second test fails without the
`announced` flag and passes with it.

```sh produces=queue.log
set -eu
out="$OUT/queue.log"
go test ./internal/acp/ -run 'TestQueuedPrompt' -count=1 -v > "$out" 2>&1
grep -c -- '--- PASS' "$out" >> "$out"
```