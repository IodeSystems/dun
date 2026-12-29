package dund

import (
	"fmt"
	"slices"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// A gate's output goes in the jobs dir its session's engine reads
// (sessionReadDirs), so the model reads it with no grant. An engine before
// v0.27 reads <temp>/dun-jobs/<id>, not <temp>/dun-<uid>/jobs/<id>, and a
// dund re-execs onto a new build while such engines stay up (adopt.go).
// A client-run engine is the client's dun, of any build. So the dir
// follows the engine: the new one when its link hello or its ready lists
// proto.CapPrivateTmp, else the legacy one, and that only when it is this
// user's (ctl.OwnLegacyDir). Never a dir in the shared temp dir another
// user made. Remove after v0.27.x, with CapPrivateTmp.

// privateTmp reports whether ses's engine reads the private temp layout.
//
// With no engine running, the next one is dund's to start, from its own
// build: the private layout.
func (ses *session) privateTmp() bool {
	ses.mu.Lock()
	eng, running := ses.eng, ses.running
	ses.mu.Unlock()
	if eng == nil || !running {
		return true
	}
	if le, ok := eng.(*linkEngine); ok && slices.Contains(le.hello.Caps, proto.CapPrivateTmp) {
		return true
	}
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	return slices.Contains(ses.engCaps, proto.CapPrivateTmp)
}

// gateJobsDir is the jobs dir a gate's output for sessionFile goes in:
// the private one when the engine reads it (privateTmp), else the legacy
// one when it is this user's; else an error the gate block says.
func gateJobsDir(privateTmp bool, sessionFile string) (string, error) {
	if privateTmp {
		return harness.MkJobsDir(sessionFile)
	}
	d := harness.LegacyJobsDir(sessionFile)
	if !ctl.OwnLegacyDir(d) {
		return "", fmt.Errorf("this session's engine is older than v0.27 and reads %s, which is not this user's private dir; restart the session to read the whole output", d)
	}
	return d, nil
}
