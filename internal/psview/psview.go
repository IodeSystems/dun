// Package psview is `dun ps --watch` on a terminal: the process table as
// an interactive view (issue i_1m7pgr5bc4bbfc89kw41m3, USER 2026-11-17).
// Rows are grouped by session and fold on enter; S cycles the sort; each
// row carries its CPU over the last minute; the selected row can be shown
// in full, killed, or its session stopped or opened. Every confirm is a
// y/n line in the footer.
//
// The data is internal/procps's, read by internal/dundcli (dundcli.PSSource);
// the styles are internal/tui's. dundcli cannot import this package (tui
// imports dundcli), so cmd/dun sets dundcli.Interactive to Run.
package psview

import (
	"context"
	"errors"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/procps"
)

// Actions are what the view does to the machine; tests replace them.
type Actions struct {
	// Kill sends SIGTERM to pid, or SIGKILL when force.
	Kill func(pid int, force bool) error
	// Stop stops a session's engine through dund.
	Stop func(id string) error
}

// Run shows the view until q, then execs `dun --resume <id>` when o asked
// for a session.
func Run(ctx context.Context, src dundcli.PSSource) error {
	if ctx == nil {
		ctx = context.Background()
	}
	m := newModel(src.Sample, Actions{Kill: kill, Stop: src.StopSession}, src.Every, procps.Cwd)
	final, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, tea.ErrInterrupted) {
			return nil
		}
		return err
	}
	if fm, ok := final.(*model); ok && fm.open != nil {
		return execResume(fm.open.id, fm.open.workspace)
	}
	return nil
}
