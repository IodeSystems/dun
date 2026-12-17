package tasksvc

import (
	"errors"
	"github.com/iodesystems/dun/internal/plansvc"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/proto"
)

// The host's side. Each interface is small, and named for what this
// package asks, so a host with no dund (dun-acp, for ACP agents) can give
// all of it: an agent it starts and stops, a way to write to it, what it
// sees of it, a word that wakes a session, the person's asks, and a place
// to keep bytes. plansvc.Runner runs the done-when checks (a task's
// ratchet is plansvc's close check).

// Engines starts and stops an owner's agent: the starter and stopper.
type Engines interface {
	// StartOwner starts owner id's agent, given a running slot (Queue),
	// and delivers what waited for it. An error gives the slot back.
	StartOwner(id string) error
	// StopOwner stops owner id's agent, to give its slot back (why says
	// so); its files stay, and the next delivery starts it again.
	StopOwner(id, why string)
}

// Writer delivers commands to a session, in order, as the host delivers
// its own words: an owner waiting for a running slot has them queued, and
// an agent asleep is started.
type Writer interface {
	WriteCommands(session string, cmds ...proto.Command) error
}

// Feed is what the host sees of its owners now, from its event feed
// (Activity and Budget note what the events say).
type Feed interface {
	OwnersNow() []OwnerNow
}

// Waker tells session to's agent notice n, for principal, from session
// from ("" the host). A notice that needs action (n.Wake) wakes the
// session when it is idle or asleep (dund: its scheduler, due now, as
// `/schedule --to` would); one that does not waits for its next turn and
// starts none. Notices for a busy or sleeping session are one message when
// they are delivered (plansvc.Inbox): one a turn's end or wake.
type Waker interface {
	Tell(principal, to, from string, n plansvc.Notice) error
}

// Approver puts an ask to the person and keeps it until they answer
// (Asks is the one this package has: it keeps them in State). The ask
// comes back with its id.
type Approver interface {
	AskPerson(principal string, ask proto.StepAsk) proto.StepAsk
}

// State keeps bytes by name, durably: the asks' index (AsksState). A
// missing name reads as nil and no error.
type State interface {
	ReadState(name string) ([]byte, error)
	WriteState(name string, b []byte) error
}

// DirState is a State in a directory: name is a file in it, written
// atomically.
type DirState string

var _ State = DirState("")

// ReadState reads dir/name; a missing file is nil.
func (d DirState) ReadState(name string) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(string(d), name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// WriteState writes dir/name atomically.
func (d DirState) WriteState(name string, b []byte) error {
	if err := os.MkdirAll(string(d), 0o700); err != nil {
		return err
	}
	return fsutil.WriteAtomic(filepath.Join(string(d), name), b, 0o600)
}
