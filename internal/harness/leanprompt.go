package harness

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/dunhome"
)

// leanprompt.go — the lean prompt's fixed core, overridable without a build
// (USER 2026-12-05: "the system prompt should be editable or overridable
// without compiling, something like an environment or a .dun dir override").
//
// The core is the persona, the request line and the finish line for the root
// (leanSystemHead + leanFlow* + leanSystemTail), and leanSystemChild for a
// sub-agent. A file replaces it whole; what dun adds at run time (the exec
// dir, the clip rule, memory, search, the deadline, MCP servers, rules, the
// standing notes, conductor mode) is still added after it, so an override
// edits the words, not the session's facts.
//
// First found wins: the environment variable (a path), the workspace's
// .dun/<name>, $DUN_HOME/<name>, else the built-in text. An empty file is no
// override. The file is read on every build of the prompt, so an edit applies
// to the next request; it changes the prompt's prefix, so the provider's cache
// starts over once.

const (
	leanPromptFile      = "lean-prompt.md"
	leanChildPromptFile = "lean-child-prompt.md"
	leanPromptEnv       = "DUN_LEAN_PROMPT"
	leanChildPromptEnv  = "DUN_LEAN_CHILD_PROMPT"
)

// leanPromptSaid keeps the log to one line per source and outcome.
var leanPromptSaid sync.Map

// leanCore is the core text: an override's, or builtin. child picks the
// sub-agent's file and variable.
func (h *Harness) leanCore(builtin string, child bool) string {
	name, env := leanPromptFile, leanPromptEnv
	if child {
		name, env = leanChildPromptFile, leanChildPromptEnv
	}
	var files []string
	if p := os.Getenv(env); p != "" {
		files = append(files, p)
	}
	if ws := h.Workspace(); ws != "" {
		files = append(files, filepath.Join(ws, ".dun", name))
	}
	files = append(files, filepath.Join(dunhome.Dir(), name))
	for i, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			// A named file that cannot be read is a mistake worth saying; a
			// default location that is absent is the normal case.
			if i == 0 && os.Getenv(env) != "" {
				leanPromptOnce(f+"\x00err", "dun: %s=%s not used: %v", env, f, err)
			}
			continue
		}
		text := strings.TrimSpace(string(b))
		if text == "" {
			continue
		}
		leanPromptOnce(f, "dun: lean prompt core from %s (%d chars)", f, len(text))
		return text + "\n"
	}
	return builtin
}

func leanPromptOnce(key, format string, args ...any) {
	if _, seen := leanPromptSaid.LoadOrStore(key, true); !seen {
		log.Printf(format, args...)
	}
}
