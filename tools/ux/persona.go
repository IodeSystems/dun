package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// A persona's brief for bin/ux-round: its agent file (.claude/agents/
// <name>.md) without the frontmatter, the Claude-specific settings (name,
// description, tools, model) between the leading "---" lines. The text
// after it is the persona and is kept word for word.

// personaText is file's text with its frontmatter taken off.
func personaText(file string) (string, error) {
	lines := strings.SplitAfter(file, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", errors.New("no frontmatter: the file does not start with ---")
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return strings.TrimLeft(strings.Join(lines[i+1:], ""), "\n"), nil
		}
	}
	return "", errors.New("the frontmatter does not end (no second ---)")
}

func runPersona(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: ux persona .claude/agents/<name>.md")
	}
	b, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	t, err := personaText(string(b))
	if err != nil {
		return fmt.Errorf("%s: %w", args[0], err)
	}
	fmt.Print(t)
	return nil
}
