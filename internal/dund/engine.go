package dund

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/datapolicy"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/managedrun"
	"github.com/iodesystems/dun/internal/outbox"
	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/dun/proto"
)

// Engine is one running `dun --engine`: commands go in on Stdin, events come out on
// Stdout, one NDJSON frame per line.
type Engine interface {
	Stdin() io.Writer
	Stdout() io.Reader
	// Wait blocks until the process is gone.
	Wait() error
	// Kill ends it now.
	Kill()
}

// outputCloser is an engine whose output dund can close from its own
// side: a stop ends the session's reader (readEvents) even when a process
// outside the engine's group still holds the write end open.
type outputCloser interface{ closeOutput() }

// Spawner starts engines. The real one execs the dun binary; tests start
// fakes.
type Spawner interface {
	Spawn(workspace string, args []string) (Engine, error)
}

// ExecSpawner runs `<Bin> --engine --workspace <ws> <args…>`.
type ExecSpawner struct {
	Bin string
	Env []string // extra environment, beside the service's own
	// EnginesDir, when set, starts engines on the engine link (--listen,
	// enginelink.go): they outlive dund's restart and the next dund adopts
	// them. Empty, or too long for a socket path: over stdio, as before.
	EnginesDir string
	// Scope starts each linked engine in a systemd scope of its own (dund
	// runs as a systemd user service).
	Scope bool
	// Version is Bin's build, when known (Adopter.EngineBuild).
	Version string
}

type execEngine struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
}

func (s ExecSpawner) Spawn(workspace string, args []string) (Engine, error) {
	if err := s.binThere(); err != nil {
		return nil, err
	}
	// A --docker engine is not on the link: its container would outlive
	// the process dund knows (docs/engine-adoption.md).
	if linkable(s.EnginesDir) && flagOf(args, "--docker") == "" {
		return s.spawnLinked(workspace, args)
	}
	return s.spawnStdio(s.Bin, os.Environ(), workspace, args)
}

// ClientEngine is how a client-run session's engine starts (proto.Create's
// Exe and Env, clientrun.go): Exe "" is the spawner's binary, Env nil
// dund's own environment. Never written to disk, never logged.
type ClientEngine struct {
	Exe string
	Env []string
}

// ClientSpawner starts an engine as a client asked (ClientEngine). Its
// engine is on stdio, never on the engine link: a client-owned session
// ends with its client, so no next dund adopts it.
type ClientSpawner interface {
	SpawnClient(workspace string, args []string, ce ClientEngine) (Engine, error)
}

// SpawnClient runs `<ce.Exe> --engine --workspace <ws> <args…>` over
// stdio, in ce.Env.
func (s ExecSpawner) SpawnClient(workspace string, args []string, ce ClientEngine) (Engine, error) {
	bin, env := s.Bin, os.Environ()
	if ce.Exe != "" {
		bin = ce.Exe
	} else if err := s.binThere(); err != nil {
		return nil, err
	}
	if ce.Env != nil {
		env = ce.Env
	}
	return s.spawnStdio(bin, env, workspace, args)
}

// spawnStdio runs bin as an engine on stdio, in env.
func (s ExecSpawner) spawnStdio(bin string, env []string, workspace string, args []string) (Engine, error) {
	cmd := exec.Command(bin, append([]string{"--engine", "--workspace", workspace}, args...)...)
	// A spawned engine never rebuilds itself; the service owns freshness.
	// DUN_DUND tells it dund is on the other end of its stdio, so it offers
	// dun_list and dun_msg (proto/peer.go).
	cmd.Env = append(append(slices.Clone(env), "DUN_CHILD=1", "DUN_DUND=1"), s.Env...)
	// dund's own stderr (dund.log under launchd, the journal under
	// systemd): each line says which engine and when, so a panic there
	// is attributable.
	cmd.Stderr = &prefixWriter{w: os.Stderr, prefix: "[engine " + flagOf(args, "--resume") + "] "}
	ownGroup(cmd)
	// Wait ends stopGrace after the process does, even when a process
	// outside its group still holds its stderr: a stop waits on the reader,
	// which waits on Wait.
	cmd.WaitDelay = stopGrace
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("spawn: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("spawn: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("spawn %s: %w", bin, err)
	}
	return &execEngine{cmd: cmd, stdin: stdin, stdout: stdout}, nil
}

func (e *execEngine) Stdin() io.Writer  { return e.stdin }
func (e *execEngine) Stdout() io.Reader { return e.stdout }
func (e *execEngine) Wait() error       { return e.cmd.Wait() }
func (e *execEngine) closeOutput()      { _ = e.stdout.Close() }
func (e *execEngine) Kill() {
	_ = e.stdin.Close()
	killGroup(e.cmd)
}

// allowedFlags are the engine flags a client may pass to create. --key is
// not among them: the engine reads the saved key, and a key in a command
// would travel through clients and logs. --resume and --continue are the
// service's to set.
var allowedFlags = map[string]bool{
	"--model": true, "--url": true, "--worktree": true, "--docker": true,
	"--docker-network": true, "--rag": true,
	// --lsp: an older TUI still sends it; the engine ignores it
	// (poly-lsp-mcp removed, cmd/dun removedFlags).
	"--lsp": true, "--rephrase": true, "--no-suggest": true, "--no-dir": true,
	"--no-tools": true, "--no-exec": true, "--settle-delay": true, "--worker": true,
	"--profile": true, "--sandbox": true, "--plan": true, "--conduct": true, "--data": true,
	"--outbox": true,
	// --deadline: a plan's time budget (internal/budget; harness
	// planspawn.go), the owner's wall time from its start.
	"--deadline": true,
	// --step-files: a step's child's watch of its spawner's plan's files:
	// (harness stepwatch.go).
	"--step-files": true,
	// --timeout, --timeout-grace: a client run's run clock (cmd/dun
	// headless_dund.go); another engine takes --timeout as a turn's bound.
	"--timeout": true, "--timeout-grace": true,
}

// takesValue are the allowed flags whose value may be the next argument.
var takesValue = map[string]bool{"--model": true, "--url": true, "--docker": true, "--settle-delay": true,
	"--profile": true, "--sandbox": true, "--plan": true, "--data": true, "--outbox": true, "--deadline": true,
	"--step-files": true, "--timeout": true, "--timeout-grace": true}

// minSettleDelay: a worker's settle self-prompt is a paid turn; a client may
// turn it off or leave it at least this long, not make it frequent.
const minSettleDelay = 30 * time.Second

func checkSettleDelay(v string) error {
	d, err := time.ParseDuration(v)
	if err != nil {
		return fmt.Errorf("engine flag --settle-delay: %q is not a duration", v)
	}
	if d > 0 && d < minSettleDelay {
		return fmt.Errorf("engine flag --settle-delay: %s is under %s (use a negative value to turn settle off)", v, minSettleDelay)
	}
	return nil
}

func checkArgs(args []string) error { return checkArgsFor(args, false) }

// withoutClientRunFlags is args less a client run's own: ClientRunFlags'
// --name=value, and --timeout and --timeout-grace (the run's clock, not
// another session's). A session /new or /resume starts from a client
// run's is no client run.
func withoutClientRunFlags(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		name, _, hasEq := strings.Cut(args[i], "=")
		switch {
		case name == "--timeout" || name == "--timeout-grace":
			if !hasEq {
				i++ // its value
			}
		case hasEq && !allowedFlags[name] && slices.Contains(proto.ClientRunFlags, strings.TrimPrefix(name, "--")):
		default:
			out = append(out, args[i])
		}
	}
	return out
}

// checkArgsFor is checkArgs; clientRun, an engine the client runs as its
// own exe, also takes proto.ClientRunFlags, each as --name=value.
func checkArgsFor(args []string, clientRun bool) error {
	for i := 0; i < len(args); i++ {
		name, _, hasEq := strings.Cut(args[i], "=")
		if clientRun && hasEq && !allowedFlags[name] && slices.Contains(proto.ClientRunFlags, strings.TrimPrefix(name, "--")) {
			continue
		}
		if !allowedFlags[name] {
			return fmt.Errorf("engine flag %q is not allowed", args[i])
		}
		val := ""
		if takesValue[name] && !hasEq {
			if i+1 >= len(args) {
				return fmt.Errorf("engine flag %s needs a value", name)
			}
			i++
			val = args[i]
			// A value that looks like a flag is not skipped unchecked.
			if strings.HasPrefix(val, "-") && name != "--settle-delay" {
				return fmt.Errorf("engine flag %s: %q is a flag, not a value", name, val)
			}
		} else if hasEq {
			_, val, _ = strings.Cut(args[i], "=")
		}
		if name == "--sandbox" {
			if _, err := sandbox.Lookup(val); err != nil {
				return fmt.Errorf("engine flag --sandbox: %w", err)
			}
		}
		if name == "--profile" {
			// The work-style profile (harness/profiles.go), or a sandbox
			// (internal/sandbox: deprecated, --profile's sandbox before
			// 2026-12-17).
			if sandbox.IsRef(val) || strings.EqualFold(val, sandbox.NoneName) {
				if _, err := sandbox.Lookup(val); err != nil {
					return fmt.Errorf("engine flag --profile: %w", err)
				}
			} else if _, err := harness.ProfileNamed(val); err != nil {
				return fmt.Errorf("engine flag --profile: %w", err)
			}
		}
		if name == "--outbox" {
			if _, ok := outbox.Parse(val); !ok {
				return fmt.Errorf("engine flag --outbox: %q is not on or off", val)
			}
		}
		if name == "--data" {
			if _, err := datapolicy.Parse(val); err != nil {
				return fmt.Errorf("engine flag --data: %w", err)
			}
		}
		if name == "--settle-delay" {
			if err := checkSettleDelay(val); err != nil {
				return err
			}
		}
		if name == "--timeout" || name == "--timeout-grace" {
			if _, err := time.ParseDuration(val); err != nil {
				return fmt.Errorf("engine flag %s: %q is not a duration", name, val)
			}
		}
	}
	return nil
}

// binThere checks, before each spawn, that the file engines run is still
// there. A dund started from dun-acp's managed dun keeps its --dun path
// for its life; when an update removed that folder, systemd-run said only
// "Failed to find executable …" (2026-12-23) and every prompt failed with
// that. Said instead: what is gone, that dund moves onto the installed
// build once nothing is busy (FollowManaged), and how to do it now.
func (s ExecSpawner) binThere() error {
	if !filepath.IsAbs(s.Bin) {
		return nil // found on PATH at exec
	}
	if fi, err := os.Stat(s.Bin); err == nil && !fi.IsDir() {
		return nil
	}
	stop := "stop dund"
	if s.EnginesDir != "" {
		stop += " (kill $(cat " + filepath.Join(filepath.Dir(filepath.Dir(s.EnginesDir)), "dund.pid") + "))"
	}
	why := fmt.Sprintf("the dun this dund (pid %d) starts engines from is gone: %s", os.Getpid(), s.Bin)
	if _, ver, ok := managedrun.Target(s.Bin); ok {
		return fmt.Errorf("%s — an update replaced it with %s. dund restarts onto %s by itself once no turn, job or sub-agent runs; "+
			"to do it now, %s and send the prompt again. Sessions are kept", why, ver, ver, stop)
	}
	return fmt.Errorf("%s; %s and send the prompt again: the dun that connects starts the next dund from itself. Sessions are kept", why, stop)
}
