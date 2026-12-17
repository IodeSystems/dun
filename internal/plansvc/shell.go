package plansvc

import (
	"context"

	"github.com/iodesystems/dun/internal/trigger"
)

// ShellRunner runs a command with bash in dir (trigger.Shell: a process
// group of its own that ctx's end kills, each stream kept apart and capped
// at 1 MiB, and Output both, in the order written). The hosts' one runner
// for done-when checks, watches and artifacts' renders: the gateway's and
// dund's, and the loops' gates. It is not confined: isolation profiles
// are not enforced on these commands yet (i_1ma0752xe41bskdabrzvcm;
// docs/sessions.md "Watches and artifacts").
func ShellRunner(dir string) Runner {
	return RunnerFunc(func(ctx context.Context, command string) ExecResult {
		r := trigger.Shell(ctx, dir, command, trigger.ShellOpts{Max: shellCap, Apart: true})
		return ExecResult{Output: r.Output, Code: r.Code, Failed: !r.Passed(), Err: r.Err, Streams: true, Stdout: r.Stdout, Stderr: r.Stderr}
	})
}

const shellCap = 1 << 20
