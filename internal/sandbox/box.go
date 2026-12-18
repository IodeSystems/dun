package sandbox

// A session's box (aw4 i_1ma0752xe41bskdabrzvcm; docs/dun-acp.md
// "Sandboxes (as built)"): where a session at a sandbox runs its
// commands. It is agentkit's isolation box (isolation.LocalHost.Acquire,
// the bwrap kind) at the session's stamp: agentkit applies the profile on
// every dimension (network, filesystem, syscalls, limits, secrets, …), and
// refuses or fails what the profile denies or this host cannot meet. dun
// adds no profile and no rule of its own; it names the box's tree, the
// session's own directories it mounts, the limits it asks (a profile from
// balanced up requires them) and the paths it hides.
//
// None runs no box. Any other stamp runs in one or does not run: there is
// no fallback to the host (a bwrap that cannot make a user namespace, no
// delegated cgroup for balanced's limits, a tree that is the person's
// home: the start is refused, saying agentkit's reason).
//
// One LocalHost per process (the engine, with its sub-agents' boxes), its
// box agent this binary (isolation.MaybeServeBoxAgent, first in main).

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/isolation"
)

// Mount is a host path a box sees at the same path: read-only, or
// writable when Write and the profile lets a mount outside the tree be
// writable (filesystem rw-outside-tree: secure denies it, so there it is
// read-only).
type Mount struct {
	Path  string
	Write bool
}

// BoxSpec is a session's box: its sandbox, its tree (read-write, the
// working directory), the session's own paths it mounts, and its base
// environment (on top of agentkit's isolation.BaseEnv).
type BoxSpec struct {
	Stamp  Stamp
	Tree   string
	Mounts []Mount
	Env    []string
}

// Box is one running box. Exec runs a command in it; Release ends it
// once every holder has released it (Hold).
type Box struct {
	host *isolation.LocalHost
	box  isolation.Box
	// Spec is the agentkit Spec it was acquired with, Resolution how.
	Spec       isolation.Spec
	Resolution isolation.Resolution

	mu   sync.Mutex
	refs int
	done bool
}

// boxHost is the process's LocalHost, made on first use.
var boxHost struct {
	once sync.Once
	h    *isolation.LocalHost
	cg   string
	err  error
}

// agentPath is the box agent: this binary. A test sets its own.
var agentPath = os.Executable

// cgroupName is the delegated cgroup sessions' boxes are made under
// (isolation.DelegatedCgroup: the same name finds the same directory, so
// every dun process on this user shares one parent).
const cgroupName = "dun_sessions"

func localHost() (*isolation.LocalHost, string, error) {
	boxHost.once.Do(func() {
		exe, err := agentPath()
		if err != nil {
			boxHost.err = fmt.Errorf("the box agent (this binary): %w", err)
			return
		}
		// No delegated cgroup: no parent, and so no limits; agentkit then
		// refuses a profile that requires them (balanced and up), saying so.
		cg, _ := isolation.DelegatedCgroup(cgroupName)
		boxHost.cg = cg
		boxHost.h, boxHost.err = isolation.NewLocalHost(isolation.LocalHostConfig{AgentPath: exe, CgroupParent: cg})
	})
	return boxHost.h, boxHost.cg, boxHost.err
}

// owner is the identity dun acquires its boxes as: the host's owner (the
// engine is).
func owner(ctx context.Context) context.Context {
	return isolation.WithIdentity(ctx, isolation.Identity{ID: "dun", Owner: true})
}

// limits are the cgroup limits a session's box asks: what balanced and up
// require (memory, pids, cpu weight; secure memory_high and the scratch
// cap too). Generous on purpose, a build's: half the machine's memory
// (at most 32 GiB), its high mark at 90% of that.
func limits() (isolation.Limits, int64) {
	mem := int64(8 << 30)
	if total := memTotal(); total > 0 {
		mem = min(total/2, 32<<30)
	}
	return isolation.Limits{MemoryMax: mem, MemoryHigh: mem / 10 * 9, Pids: 8192, CPUWeight: 100}, 16 << 30
}

// memTotal is /proc/meminfo's MemTotal in bytes, 0 when unread.
func memTotal() int64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), "MemTotal:"); ok {
			kb, err := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB")), 10, 64)
			if err == nil {
				return kb << 10
			}
		}
	}
	return 0
}

// agentkitSpec is s as agentkit's Spec on this host: the profile at the
// stamp's ref, the bwrap kind, the limits when there is a cgroup to hold
// them, the protected paths hidden, and each writable mount read-only
// where the profile denies a writable mount outside the tree.
func agentkitSpec(s BoxSpec, cg string) (isolation.Spec, error) {
	if err := Verify(s.Stamp); err != nil {
		return isolation.Spec{}, err
	}
	tree, err := filepath.Abs(s.Tree)
	if err != nil {
		return isolation.Spec{}, err
	}
	if err := TreeHoldsProtected(s.Stamp, tree); err != nil {
		return isolation.Spec{}, err
	}
	spec := isolation.Spec{
		Kind: isolation.KindBwrap,
		Tree: tree,
		Env:  mergeEnv(isolation.BaseEnv(), s.Env),
		// No Reason: agentkit reads one as the spec layer loosening the
		// profile for what the Spec asks. dun never loosens it.
		Profile: &isolation.ProfileSpec{Name: s.Stamp.Ref()},
		Hide:    hidden(),
	}
	if cg != "" {
		spec.Limits, spec.ScratchMax = limits()
	}
	for _, m := range s.Mounts {
		if m.Path == "" || m.Path == tree {
			continue
		}
		if _, err := os.Stat(m.Path); err != nil {
			continue // nothing to bind
		}
		spec.Mounts = append(spec.Mounts, isolation.Mount{Src: m.Path, RW: m.Write})
	}
	// A writable mount outside the tree is the profile's to allow: where it
	// is denied, the session's directories are bound read-only instead.
	if e, err := isolation.ExplainProfile(spec, isolation.ProfileOptions{}); err == nil {
		for _, r := range e.Records {
			if r.Dimension == isolation.DimFilesystem && r.Item == "rw-outside-tree" && r.Verdict == "refused" {
				for i := range spec.Mounts {
					spec.Mounts[i].RW = false
				}
			}
		}
	}
	return spec, nil
}

// mergeEnv is base with over's entries, a key in over replacing base's.
func mergeEnv(base, over []string) []string {
	out := slices.Clone(base)
	for _, kv := range over {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		out = slices.DeleteFunc(out, func(e string) bool { return strings.HasPrefix(e, k+"=") })
		out = append(out, kv)
	}
	return out
}

// Check reports whether a box for s can run here, without starting one
// (agentkit's Resolve: the kind's probes, the profile's refusals and what
// it requires): the start's fail-closed check. None needs no box.
func Check(ctx context.Context, s BoxSpec) error {
	if IsNone(s.Stamp) {
		return nil
	}
	h, cg, err := localHost()
	if err != nil {
		return unavailable(s.Stamp, err)
	}
	spec, err := agentkitSpec(s, cg)
	if err != nil {
		return unavailable(s.Stamp, err)
	}
	if _, err := h.Resolve(owner(ctx), spec); err != nil {
		return unavailable(s.Stamp, err)
	}
	return nil
}

// ErrUnavailable is what Check and Open's refusal matches: the sandbox
// cannot run here, and nothing ran outside it.
var ErrUnavailable = errors.New("sandbox unavailable")

type unavailableError struct {
	stamp Stamp
	err   error
}

func (e *unavailableError) Error() string {
	return fmt.Sprintf("sandbox %s cannot run here, so nothing runs (dun never runs a sandboxed session's commands outside its box): %v", Name(e.stamp), e.err)
}

func (e *unavailableError) Unwrap() []error { return []error{ErrUnavailable, e.err} }

func unavailable(s Stamp, err error) error { return &unavailableError{stamp: s, err: err} }

// Open starts the box for s (None is an error: it has none). The box is
// held once; Hold adds a holder, Release drops one and ends the box with
// the last.
func Open(ctx context.Context, s BoxSpec) (*Box, error) {
	if IsNone(s.Stamp) {
		return nil, errors.New("sandbox none has no box")
	}
	h, cg, err := localHost()
	if err != nil {
		return nil, unavailable(s.Stamp, err)
	}
	spec, err := agentkitSpec(s, cg)
	if err != nil {
		return nil, unavailable(s.Stamp, err)
	}
	b, res, err := h.Acquire(owner(ctx), spec)
	if err != nil {
		return nil, unavailable(s.Stamp, err)
	}
	return &Box{host: h, box: b, Spec: spec, Resolution: res, refs: 1}, nil
}

// Exec starts a command in the box. Its context bounds the command (a
// done ctx kills its process group), so a long-lived shell is given one
// that outlives any single call.
func (b *Box) Exec(ctx context.Context, ex isolation.ExecSpec) (isolation.Process, error) {
	return b.box.Exec(owner(ctx), ex)
}

// Hold adds a holder: a shell donated to a job keeps its box until it ends.
func (b *Box) Hold() {
	b.mu.Lock()
	b.refs++
	b.mu.Unlock()
}

// Release drops a holder; the last ends the box (agentkit's Release: its
// processes, its cgroup, its scratch).
func (b *Box) Release() {
	b.mu.Lock()
	b.refs--
	last := b.refs <= 0 && !b.done
	if last {
		b.done = true
	}
	b.mu.Unlock()
	if last {
		_, _ = b.host.Release(context.Background(), b.box.ID(), isolation.ReleaseOptions{})
	}
}
