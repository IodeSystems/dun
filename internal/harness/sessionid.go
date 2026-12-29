package harness

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
)

// NewSessionID claims a fresh session id and makes its empty transcript,
// <dir>/<id>.jsonl. Every engine-made id comes from here: a standalone dun
// (NewSessionFile) and dund's owners (internal/dund newOwnerFile).
//
// The id is the time to the second, "20060102-150405", and a taken one gets
// "-2", "-3"…, which sorts after the bare id and before the next second's.
// Taken means any of:
//   - skip says so (dund: a session it has in memory);
//   - its session dir is there (ctl.ClaimSessionDir: an exclusive Mkdir
//     in this user's private temp root, <temp>/dun-<uid>), so two
//     processes in any workspaces on this host never share an id, its
//     isolation tmp or its socket;
//   - its transcript is there (O_EXCL in dir): an older session of this
//     workspace, from before a reboot cleared the temp dir.
//
// When the temp root is refused the id is claimed in dir alone, and the
// reason is logged: the session then has no isolation tmp, and its socket
// is in $DUN_HOME/run (harness ctlPaths).
func NewSessionID(dir string, now time.Time, skip func(id string) bool) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	base := now.Format("20060102-150405")
	hostWide := true
	for n := 1; n <= 999; n++ {
		id := base
		if n > 1 {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		if skip != nil && skip(id) {
			continue
		}
		claimed := ""
		if hostWide {
			d, err := ctl.ClaimSessionDir(id)
			switch {
			case errors.Is(err, os.ErrExist):
				continue
			case err != nil:
				log.Printf("dun: session ids are not claimed host-wide: %v", err)
				hostWide = false
			default:
				claimed = d
			}
		}
		f, err := os.OpenFile(filepath.Join(dir, id+".jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			if claimed != "" {
				_ = os.Remove(claimed) // empty: made just now
			}
			continue
		}
		if err != nil {
			return "", err
		}
		f.Close()
		return id, nil
	}
	return "", fmt.Errorf("no session id free in %s", base)
}
