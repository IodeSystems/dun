package dundcli

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/iodesystems/dun/internal/dund"
	"github.com/spf13/cobra"
)

// Start reaches dund, starting it when nothing listens (Dial through tui.DialDund, set
// by cmd/dun: the client's start, the installed service's when there is
// one). nil in a binary without it.
var Start func() (net.Conn, error)

// wakeCmd is `dund wake`: start dund when its last stop left it work —
// a cut turn to continue, a question to ask again, sub-agents to resume,
// held messages, engines to adopt (dund.RecordedWork) — and none is
// running. dun-acp runs it with its dun at its own start (acpgw WakeDund),
// so what an upgrade, a reboot or the gateway's own restart cut resumes at
// once, with no one at a desk (Carl 2026-12-18). Nothing to do is not an
// error. With --start it starts dund whatever waits: a gateway in setup
// mode runs it for its Set up (docs/product.md "Phase 0, step by step"
// step 9: a gateway needs dund; acpgw setup.go).
func wakeCmd(l *loader) *cobra.Command {
	var always bool
	c := &cobra.Command{
		Use:   "wake",
		Short: "start dund when its last stop left work to resume (dun-acp runs it at its start); --start: start it anyway",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l.load()
			if pid, up := Running(l.home); up {
				fmt.Fprintf(cmd.OutOrStdout(), "dund is running (pid %d)\n", pid)
				return nil
			}
			ses, engs, err := dund.RecordedWork(filepath.Join(l.home, "dund"))
			if err != nil && !always {
				return err
			}
			if ses == 0 && engs == 0 && !always {
				fmt.Fprintln(cmd.OutOrStdout(), "dund is not running, and nothing waits for it")
				return nil
			}
			if Start == nil {
				return errors.New("this binary cannot start dund")
			}
			// The client's start reads DUN_HOME (dunconfig.DunHome).
			if err := os.Setenv("DUN_HOME", l.home); err != nil {
				return err
			}
			c, err := Start()
			if err != nil {
				return err
			}
			c.Close()
			fmt.Fprintf(cmd.OutOrStdout(), "started dund: %d session(s) to resume, %d engine(s) to adopt\n", ses, engs)
			return nil
		},
	}
	c.Flags().BoolVar(&always, "start", false, "start dund even when nothing waits for it")
	return c
}
