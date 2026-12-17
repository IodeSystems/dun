package tasksvc

import (
	"errors"
	"fmt"
	"strings"
)

// TaskUsage is /task's usage.
const TaskUsage = `usage: /task new "<title>" [--done-when "<check>"] [--context <file>] [--folder <dir>] [--model <model>] [--budget <$>] [--profile <isolation profile>] [--worktree] [--for <step>]`

// ParseTaskNew reads `/task new …` as words (split as a shell splits
// them): "new", the title (the words before the first flag, joined), and
// the flags. contextFile is --context's file, for the host to read.
func ParseTaskNew(words []string) (o CreateOpts, contextFile string, err error) {
	if len(words) == 0 || words[0] != "new" {
		return CreateOpts{}, "", errors.New(TaskUsage)
	}
	var title []string
	for i := 1; i < len(words); i++ {
		w := words[i]
		if !strings.HasPrefix(w, "--") {
			title = append(title, w)
			continue
		}
		name, val, eq := strings.Cut(w, "=")
		if name == "--worktree" {
			o.Worktree = true
			continue
		}
		var dst *string
		switch name {
		case "--done-when":
			dst = &o.DoneWhen
		case "--context":
			dst = &contextFile
		case "--folder":
			dst = &o.Folder
		case "--model":
			dst = &o.Model
		case "--budget":
			dst = &o.Budget
		case "--profile":
			dst = &o.Profile
		case "--for":
			dst = &o.For
		default:
			return CreateOpts{}, "", fmt.Errorf("%s: not a flag of /task new\n%s", name, TaskUsage)
		}
		if !eq {
			if i+1 >= len(words) {
				return CreateOpts{}, "", fmt.Errorf("%s needs a value\n%s", name, TaskUsage)
			}
			i++
			val = words[i]
		}
		*dst = val
	}
	o.Title = strings.Join(title, " ")
	if strings.TrimSpace(o.Title) == "" {
		return CreateOpts{}, "", errors.New(TaskUsage)
	}
	return o, contextFile, nil
}
