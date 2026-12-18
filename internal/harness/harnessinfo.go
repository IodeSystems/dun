package harness

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
)

// What dun is, for whoever has to say (USER 2026-10-27, critical): a
// repo's rules often ask a PR or a commit to name the agent, its model and
// version. dun does not read those rules; it says what it is three ways:
//
//	the session tool                the model asks (session_tool.go)
//	dun session <id> info [--context]   a person or a script; reads <session>.harness.json
//	DUN_SESSION_ID                  in the environment of every command dun runs
//	dun session [<id>] attribution  the agent line for a commit or PR: harness, version, model, effort
//
// and the system prompt introduces it as dun (👷) with its session id.

// Icon is dun's when one character is wanted.
const Icon = "👷"

// HarnessInfo is what dun is in this session.
type HarnessInfo struct {
	Name      string       `json:"name"`
	Icon      string       `json:"icon"`
	Version   string       `json:"version"`
	Harness   string       `json:"harness"`
	SessionID string       `json:"session_id"`
	Workspace string       `json:"workspace"`
	Model     string       `json:"model"`
	Provider  string       `json:"provider,omitempty"`
	Effort    string       `json:"effort"`
	Git       *GitInfo     `json:"git,omitempty"`
	Context   *ContextInfo `json:"context,omitempty"`
	Updated   string       `json:"updated"`
}

// GitInfo is the workspace's branch, the branch it is based on, and the
// worktree when dun made one.
type GitInfo struct {
	Branch   string `json:"branch,omitempty"`
	Base     string `json:"base,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Worktree string `json:"worktree,omitempty"`
}

// ContextInfo is /context config's settings and how full the window is.
type ContextInfo struct {
	Max           int     `json:"max"`
	MaxFrom       string  `json:"max_from,omitempty"`
	CompactBuffer int     `json:"compact_buffer"`
	ToolLOD       int     `json:"tool_lod"`
	RecapNudge    int     `json:"recap_nudge"`
	Ceiling       int     `json:"ceiling"`
	CacheTTL      int     `json:"cache_ttl,omitempty"`
	Budget        float64 `json:"budget,omitempty"` // per-model spend budget (money), 0 = not set
}

// SessionID is this session's id: its log's name; "" in memory.
func (h *Harness) SessionID() string {
	// filepath.Base("") is ".": every in-memory session had the id "." and
	// so one control socket, $DUN_HOME/run/..sock (ctlPaths). Two at once,
	// as parallel tests run them, took each other's socket
	// (i_1m7rcydjs33e96z8aghtwq, 2026-12-07).
	if h.cfg.SessionFile == "" {
		return ""
	}
	if id := h.childID(); id != "" {
		return id // a sub-agent's: <parent>.<n> (childid.go)
	}
	return strings.TrimSuffix(filepath.Base(h.cfg.SessionFile), ".jsonl")
}

// cacheSessionID names this session to agentkit (prompt_cache_key): its log's
// name, or a random id for an in-memory session, fixed for the harness.
func (h *Harness) cacheSessionID() string {
	if id := h.SessionID(); id != "" {
		return id
	}
	return "dun-mem-" + rand.Text()
}

// HarnessInfo is what dun is now.
func (h *Harness) HarnessInfo() HarnessInfo {
	v := h.cfg.Version
	if v == "" {
		v = "dev"
	}
	max, from, buf, lod, nudge, ceil, ttl, budget := h.ContextSettings()
	in := HarnessInfo{Name: "dun", Icon: Icon, Version: v, Harness: "dun", Workspace: h.cfg.Workspace,
		Model: h.cfg.Endpoint.Model, Provider: h.cfg.Provider, Effort: h.Effort(),
		Context: &ContextInfo{Max: max, MaxFrom: from, CompactBuffer: buf, ToolLOD: lod, RecapNudge: nudge, Ceiling: ceil, CacheTTL: ttl, Budget: budget},
		Updated: time.Now().UTC().Format(time.RFC3339)}
	if h.cfg.SessionFile != "" {
		in.SessionID = h.SessionID()
	}
	in.Git = h.gitInfo()
	return in
}

// gitInfo is the workspace's branch and base; nil outside a repo.
func (h *Harness) gitInfo() *GitInfo {
	if wt := h.Worktree(); wt != nil && wt.Branch != "" {
		return &GitInfo{Branch: wt.Branch, Base: wt.BaseBranch, Worktree: wt.Path, Commit: gitOut(wt.Path, "rev-parse", "--short", "HEAD")}
	}
	dir := h.cfg.Workspace
	branch := gitOut(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if branch == "" {
		return nil
	}
	base := strings.TrimPrefix(gitOut(dir, "rev-parse", "--abbrev-ref", "origin/HEAD"), "origin/")
	return &GitInfo{Branch: branch, Base: base, Commit: gitOut(dir, "rev-parse", "--short", "HEAD")}
}

func gitOut(dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// HarnessInfoFile is where a session's facts are kept, beside its log.
func HarnessInfoFile(sessionFile string) string {
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".harness.json"
}

// writeHarnessInfo keeps <session>.harness.json current, for dun session
// <id> info and attribution. A child has its own (<parent>.sub<N>.harness.json):
// its model and effort are not its parent's, and its commands' $DUN_SESSION_ID
// names it (withExecEnv). Quiet: a session without a file, or a failed write,
// says nothing. After Close it writes nothing: a late caller (an effort
// change, a turn ending) could otherwise write after the session's folder
// was let go.
func (h *Harness) writeHarnessInfo() {
	if h.cfg.SessionFile == "" {
		return
	}
	h.infoMu.Lock()
	defer h.infoMu.Unlock()
	if h.infoClosed {
		return
	}
	b, err := json.MarshalIndent(h.HarnessInfo(), "", "  ")
	if err != nil {
		return
	}
	_ = fsutil.WriteAtomic(HarnessInfoFile(h.cfg.SessionFile), append(b, '\n'), 0o600)
	// The model's copy, $DUN_HARNESS (harnessTmpPath): in the isolation tmp,
	// so exec reads it on the host and under --docker alike.
	if p := h.harnessTmpPath(); p != "" {
		_ = fsutil.WriteAtomic(p, append(b, '\n'), 0o600)
	}
}

// harnessTmpPath is the model's copy of the harness info, $DUN_HARNESS in
// exec's environment (USER 2026-11-06: harness info replaces the session tool
// with one line). "" for a child or a session without an isolation tmp.
func (h *Harness) harnessTmpPath() string {
	if h.cfg.SessionFile == "" || h.cfg.Parent != nil {
		return ""
	}
	tmp := h.isoTmp()
	if tmp == "" {
		return ""
	}
	return filepath.Join(tmp, "harness.json")
}

// withExecEnv gives exec's commands $DUN_HARNESS, $DUN_SESSION_ID and liveEnv's. Per backend, not the
// process environment: a child harness runs in the same process.
func (h *Harness) withExecEnv(e ExecBackend) ExecBackend {
	var env []string
	if p := h.harnessTmpPath(); p != "" {
		env = append(env, "DUN_HARNESS="+p)
	}
	// $DUN_SESSION_ID is per process (main.go), so a child's commands would
	// name its parent, and dun session attribution would print the parent's
	// model. A child with no log names no session rather than the parent's.
	if h.cfg.SessionFile != "" {
		env = append(env, "DUN_SESSION_ID="+h.SessionID())
	} else if h.cfg.Parent != nil {
		env = append(env, "DUN_SESSION_ID=")
	}
	// dunctl (ctl.go): the session, the control socket and the
	// token; on the host, a dir with only `dunctl` first on PATH; in a
	// container, this binary mounted as /usr/local/bin/dunctl and the jobs
	// dir (jobsctl.go).
	ctlEnv := h.env()
	host := append(slices.Clone(env), ctlEnv...)
	if ctlEnv != nil {
		if dir := h.binDir(); dir != "" {
			host = append(host, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		}
		host = append(host, h.mCPEnv(true, DockerExec{})...) // dun_mcp, @iodesystems/dun-mcp (mcplib.go)
	}
	switch b := e.(type) {
	case *HostShell:
		b.Env, b.Live = host, h.liveEnv
		h.boxShell(b) // the session's sandbox (sandbox.go)
	case HostExec:
		b.Env, b.Live = host, h.liveEnv
		return b
	case DockerExec:
		b.Env, b.Live = append(env, ctlEnv...), h.liveEnv
		if ctlEnv != nil {
			b.Env = append(b.Env, h.mCPEnv(false, b)...) // the lib is in the isolation tmp's mount
			b.Bin, _ = h.bin()
			b.JobsDir = h.jobsDir()
			b.PlanDir = h.planDir()
			_ = os.MkdirAll(b.PlanDir, 0o755) // a missing volume source is made by the daemon, as root
			b.SessionDir = h.sessionDir()
			_ = os.MkdirAll(b.SessionDir, 0o700)
		}
		return b
	}
	return e
}

// liveEnv is what a command is told about the agent running it, read when
// the command starts: $DUN_MODEL_ID, $DUN_EFFORT, $DUN_HARNESS_VERSION,
// $DUN_HARNESS_NAME, $DUN_PROVIDER. A child's are its own. ($DUN_HARNESS is
// taken: it names the harness.json file.) A fact that is not known is left
// out, not guessed. A long-lived child process (an MCP server, a job that
// outlives its turn) has only its start-time values; it runs
// `dun session attribution` for the current ones.
func (h *Harness) liveEnv() []string {
	v := h.cfg.Version
	if v == "" {
		v = "dev"
	}
	var env []string
	for _, kv := range [][2]string{{"DUN_HARNESS_NAME", "dun"}, {"DUN_HARNESS_VERSION", v},
		{"DUN_MODEL_ID", h.cfg.Endpoint.Model}, {"DUN_PROVIDER", h.cfg.Provider}, {"DUN_EFFORT", h.Effort()}} {
		if kv[1] != "" {
			env = append(env, kv[0]+"="+kv[1])
		}
	}
	return env
}

// identityLine says where dun's harness info is (USER 2026-10-27: asked for
// a one-character icon, the model answered 👷). "You are dun" is said once,
// in the prompt's head.
func (h *Harness) identityLine() string {
	// A file named by an env var, not a tool (USER 2026-11-06): no schema on
	// every request. No session id or version in the line itself, so the
	// prompt's text is the same in every session (the provider's cache) and
	// nothing here goes stale. Only where exec can read it.
	// Not under --non-interactive: no project rules ask a benchmark or a
	// script run to name the agent in a commit (USER 2026-11-07, prompt trim).
	if h.harnessTmpPath() == "" || h.cfg.Exec == nil || h.cfg.NonInteractive {
		return ""
	}
	return "\n\nHarness info (dun version, session, model, effort, branch) is the JSON file $DUN_HARNESS; " +
		"copy from it when a project's rules ask a commit, PR or report to name the agent, model or version."
}
