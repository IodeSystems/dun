# Test plan: st_1ma5np1jw4fry25f25d9b9

A model-only meta note, live, shows as the chip the replay already draws. The TUI test feeds the event cmd/dun emits for a models note — a proto.Notification carrying the tag, marshalled as the engine marshals it — and checks: the chip says a meta note occurred and which kind; the note's text is hidden until the chip is opened; enter opens it to the text; the chip is one line and not a notice row; a plain notification draws no chip. (TestMetaNoteShowsLiveAsANoteChip, with the replay test TestMetaNoteShowsAsAnExpandableChip.)

```sh produces=out.log inputs=internal/tui/tui_events.go,internal/tui/meta_note_test.go
go test ./internal/tui/ -run 'TestMetaNote' -count=1 > "$OUT/out.log" 2>&1
cat "$OUT/out.log"
```

The store carries the note to the hook: a model-only notification appended to the session store reaches onMetaNote with its tag and text, and never the plain onNotify ping; a plain notification does the reverse. (The hook's only caller in the tree is cmd/dun, which turns it into the proto.Notification the block above proves the TUI draws; the child config drops it, as it drops OnNotify.)

```sh produces=out.log inputs=internal/harness/store.go,internal/harness/harness.go
cat > internal/harness/zz_metanote_hook_test.go <<'EOF'
package harness

import (
	"context"
	"testing"

	"github.com/iodesystems/agentkit/agent"
)

// The models-note hook carries a model-only note — its tag and text — to a
// live UI, and the plain ping never carries one.
func TestMetaNoteHookFiresLive(t *testing.T) {
	s, err := openSessionStore("")
	if err != nil {
		t.Fatal(err)
	}
	var gotTag, gotText, pinged string
	s.onMetaNote = func(tag, text string) { gotTag, gotText = tag, text }
	s.onNotify = func(text string) { pinged = text }
	ctx := context.Background()
	if err := s.Append(ctx, "s", agent.Entry{Kind: agent.KindNotification, Tag: "idle_check", Content: "the turn is idle", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if gotTag != "idle_check" || gotText != "the turn is idle" {
		t.Errorf("the model-only note did not reach the hook: tag %q text %q", gotTag, gotText)
	}
	if pinged != "" {
		t.Errorf("the plain ping carried the model-only note: %q", pinged)
	}
	pinged = ""
	if err := s.Append(ctx, "s", agent.Entry{Kind: agent.KindNotification, Content: "the job finished", CreatedAt: 2}); err != nil {
		t.Fatal(err)
	}
	if pinged != "the job finished" {
		t.Errorf("the plain note did not reach the ping: %q", pinged)
	}
	if gotTag != "idle_check" {
		t.Errorf("the plain note reached the meta hook: %q", gotTag)
	}
}
EOF
trap 'rm -f internal/harness/zz_metanote_hook_test.go' EXIT
go test ./internal/harness/ -run TestMetaNoteHookFiresLive -count=1 > "$OUT/out.log" 2>&1
rm -f internal/harness/zz_metanote_hook_test.go
cat "$OUT/out.log"
```

The changed files are gofmt-clean.

```sh produces=out.log inputs=proto/events.go,internal/tui/tui_events.go,internal/tui/meta_note_test.go,internal/harness/store.go,internal/harness/harness.go,internal/harness/subagent.go,cmd/dun/main.go
files="proto/events.go internal/harness/store.go internal/harness/harness.go internal/harness/subagent.go cmd/dun/main.go cmd/dun/childhost.go cmd/dun/childhost_test.go internal/tui/tui_events.go internal/tui/meta_note_test.go"
flagged=$(gofmt -l $files 2>&1)
if [ -n "$flagged" ]; then
  printf 'gofmt flags:\n%s\n' "$flagged" > "$OUT/out.log"
  exit 1
fi
printf 'gofmt clean: %s\n' "$files" > "$OUT/out.log"
```

The change builds and vets clean across the packages it touches (harness, tui, cmd/dun, proto) — the compiler and vet half of `bin/pre-commit.sh`; the test half is the blocks above and the project check `done` runs.

```sh produces=out.log inputs=proto/events.go,internal/tui/tui_events.go,internal/tui/meta_note_test.go,internal/harness/store.go,internal/harness/harness.go,internal/harness/subagent.go,cmd/dun/main.go,cmd/dun/childhost.go
set -e
go build ./...
go vet ./internal/harness/ ./internal/tui/ ./cmd/dun/ ./proto/
printf 'build+vet ok\n' >> "$OUT/out.log"
```
