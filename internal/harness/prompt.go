package harness

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/dunhome"
)

// prompt.go — the prompt's fixed core, overridable without a build
// (USER 2026-12-05: "the system prompt should be editable or overridable
// without compiling, something like an environment or a .dun dir override").
//
// The core is the persona, the request line and the finish line for the root
// (systemHead + flow* + systemTail), and systemChild for a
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
	promptFile      = "prompt.md"
	childPromptFile = "child-prompt.md"
	promptEnv       = "DUN_PROMPT"
	childPromptEnv  = "DUN_CHILD_PROMPT"
)

// The names before 2026-12-10, still read: an override written under them
// keeps working. The new name wins where both are set.
var oldPromptNames = map[string]string{
	promptFile: "lean-prompt.md", childPromptFile: "lean-child-prompt.md",
	promptEnv: "DUN_LEAN_PROMPT", childPromptEnv: "DUN_LEAN_CHILD_PROMPT",
}

// promptSaid keeps the log to one line per source and outcome.
var promptSaid sync.Map

// core is the core text: an override's, or builtin. child picks the
// sub-agent's file and variable.
func (h *Harness) core(builtin string, child bool) string {
	name, env := promptFile, promptEnv
	if child {
		name, env = childPromptFile, childPromptEnv
	}
	if os.Getenv(env) == "" && os.Getenv(oldPromptNames[env]) != "" {
		env = oldPromptNames[env]
	}
	var files []string
	if p := os.Getenv(env); p != "" {
		files = append(files, p)
	}
	for _, n := range []string{name, oldPromptNames[name]} {
		if ws := h.Workspace(); ws != "" {
			files = append(files, filepath.Join(ws, ".dun", n))
		}
	}
	for _, n := range []string{name, oldPromptNames[name]} {
		files = append(files, filepath.Join(dunhome.Dir(), n))
	}
	for i, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			// A named file that cannot be read is a mistake worth saying; a
			// default location that is absent is the normal case.
			if i == 0 && os.Getenv(env) != "" {
				promptOnce(f+"\x00err", "dun: %s=%s not used: %v", env, f, err)
			}
			continue
		}
		text := strings.TrimSpace(string(b))
		if text == "" {
			continue
		}
		promptOnce(f, "dun: prompt core from %s (%d chars)", f, len(text))
		return text + "\n"
	}
	return builtin
}

func promptOnce(key, format string, args ...any) {
	if _, seen := promptSaid.LoadOrStore(key, true); !seen {
		log.Printf(format, args...)
	}
}
