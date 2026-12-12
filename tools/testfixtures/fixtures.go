package main

import "path/filepath"

// jobs is every fixture: this tree's dun, and the pinned real releases
// (releases.go). The tests that run each are named beside it. Everything
// else a test runs is the test binary itself, playing the program it
// needs (the helper-process pattern: its TestMain runs the fake when an
// env var says so), or a stand-in file whose build information the test
// gives it (updatetest.FakeBuilds): none of it is built here.
func jobs(root, releases string) ([]job, error) {
	js := []job{
		// cmd/dun (testDun, and the new side of the adoption test),
		// internal/harness (builtDun, the dunctl the CLI-through-bash
		// tests run) and internal/update (this tree's build reads as a
		// source build): a static dun, no ldflags.
		dunJob("dun", []string{"CGO_ENABLED=0"}),
	}
	rs, err := releaseJobs(root, releases)
	if err != nil {
		return nil, err
	}
	return append(js, rs...), nil
}

// dunJob builds cmd/dun of this tree.
func dunJob(name string, env []string, args ...string) job {
	return job{names: []string{name}, do: func(b *builder, c *jobCtx) error {
		out, err := c.b.out()
		if err != nil {
			return err
		}
		if err := goBuild(filepath.Join(b.root, "cmd", "dun"), env, out, args...); err != nil {
			return err
		}
		return c.done(out)
	}}
}
