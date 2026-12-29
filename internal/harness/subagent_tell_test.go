package harness

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/llm"
)

// A working child is told the way the main session is told mid-turn: the
// message is queued on its harness and read at its next round boundary,
// and its one report covers it (docs/decisions.md, "Telling a working
// sub-agent").

// gated is round, run only once release is closed; started closes when the
// round begins, so the test knows the child is mid-round.
func gated(round roundFn, started, release chan struct{}) roundFn {
	return func(ctx context.Context, msgs []llm.Message, out chan<- llm.StreamChunk) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		round(ctx, msgs, out)
	}
}

// seen records the messages a round was sent, then runs round.
func seen(mu *sync.Mutex, into *[]llm.Message, round roundFn) roundFn {
	return func(ctx context.Context, msgs []llm.Message, out chan<- llm.StreamChunk) {
		mu.Lock()
		*into = msgs
		mu.Unlock()
		round(ctx, msgs, out)
	}
}

// A child takes images as the session does, through the same gate
// (turngate.go): to a working child the message is held and starts the
// turn after the running one; to an idle child it starts a run.

// hasImage reports whether a round was sent an image part.
func hasImage(msgs []llm.Message) bool {
	for _, m := range msgs {
		for _, p := range m.Parts {
			if p.Type == "image_url" && p.ImageURL != nil {
				return true
			}
		}
	}
	return false
}

// partsText is the text parts a round was sent (a message with images
// carries its text there, not in Content).
func partsText(msgs []llm.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		for _, p := range m.Parts {
			b.WriteString(p.Text + "\n")
		}
	}
	return b.String()
}

// kidImage writes a PNG and returns the message that attaches it.
func kidImage(t *testing.T, text string) UserInput {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.png")
	writePNG(t, path, 4, 4, false)
	label := "[image 1: a.png]"
	return UserInput{Text: text + " " + label, Images: []ImageInput{{Path: path, Label: label}}}
}

// failRound is a round the provider fails.
func failRound(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
	out <- llm.StreamChunk{Error: "401 bad key", Done: true}
}
