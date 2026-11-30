package main

import (
	"context"
	"encoding/json"
	"log"
	"strings"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// editorCmd is the control command "editor" from dun acp: "offer <json>"
// (proto.EditorOffer). It answers nothing: the bridge sent no prompt.
func editorCmd(ctx context.Context, h *harness.Harness, action string) {
	verb, arg, _ := strings.Cut(action, " ")
	switch verb {
	case "offer":
		var o proto.EditorOffer
		if err := json.Unmarshal([]byte(arg), &o); err != nil {
			log.Printf("dun: editor offer: %v", err) // the error names no value
			return
		}
		line, err := h.ApplyEditorOffer(ctx, o)
		log.Printf("dun: %s", line)
		if err != nil {
			log.Printf("dun: editor servers: %v", err)
		}
	default:
		log.Printf("dun: editor: unknown action %q", verb)
	}
}
