// Package trust is dun-acp-root: the small root helper a separate-user
// install sets up with its one elevation (docs/dun-acp.md "Trust: the one
// elevation"; decisions.md "dun-acp-root is a mode of dun-acp, called
// through a fixed sudoers or polkit rule, and checks each change's
// approval itself").
//
// It does a fixed set of things (Verbs) and nothing else: no shell, no
// command or path from the caller but a folder to grant (confined to what
// the person owns, paths.go) and a downloaded build (checked against the
// release key). It is reachable only by the person's account: a sudoers
// rule (or polkit) for exactly its path and fixed arguments, the request
// on stdin; the dun user has no rule, and its service runs with
// NoNewPrivileges. Each use is a system change approved with a passkey or
// the authenticator's code, which the helper checks itself against what it
// pinned when it was linked (acpsys/trust.go), or a local request the
// person typed at the machine; each is kept in its run log, and the
// approved ones are in the system's History.
//
// Everything it touches goes through Env: Root (every system path is
// under it; "/" for real, a temp dir in tests), Run (every command it
// runs: useradd, setfacl, systemctl, …), Users, the clock and the caller's
// environment, so the tests run it whole without root.
package trust

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/acpsys"
)

// Fixed paths, as on the machine (Env.Root is prefixed to each).
const (
	HelperPath  = "/usr/local/libexec/dun-acp-root"
	ConfigPath  = "/etc/dun-acp/trust.json"
	SudoersPath = "/etc/sudoers.d/dun-acp-root"
	// polkit: the action (exec of the helper) and the rule allowing the
	// person, used where there is no sudo.
	PolkitPolicyPath = "/usr/share/polkit-1/actions/com.iodesystems.dun-acp.root.policy"
	PolkitRulesPath  = "/etc/polkit-1/rules.d/49-dun-acp-root.rules"
	PolkitAction     = "com.iodesystems.dun-acp.root"
	UnitDir          = "/etc/systemd/system"
	LaunchDaemonDir  = "/Library/LaunchDaemons"
	// The forwarder's socket: the dun gateway's one way to the helper,
	// through a process of the person's (forward.go).
	SocketDir  = "/run/dun-acp-trust"
	SocketPath = SocketDir + "/trust.sock"
	// ForwarderUnit is the forwarder's service (User= the person).
	ForwarderUnit = "dun-acp-trust"
)

// Methods: how the person's account reaches the helper.
const (
	MethodSudo   = "sudo"
	MethodPolkit = "polkit"
)

// Account is a user on the machine.
type Account struct {
	Name string `json:"name"`
	UID  int    `json:"uid"`
	GID  int    `json:"gid"`
	Home string `json:"home"`
}

// Run is one use of the helper, kept in its log (the newest MaxRuns).
type Run struct {
	At     int64  `json:"at"` // unix ms
	Verb   string `json:"verb"`
	Arg    string `json:"arg,omitempty"`    // the folder, the version
	Hash   string `json:"hash,omitempty"`   // the approved change's hash (hex); "" for a local request
	Method string `json:"method,omitempty"` // passkey, totp, or local (typed at the machine)
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

// MaxRuns is how many runs the helper keeps.
const MaxRuns = 50

// Config is /etc/dun-acp/trust.json: root's, mode 0600.
type Config struct {
	V        int     `json:"v"`
	Platform string  `json:"platform"` // linux, darwin
	Method   string  `json:"method"`   // sudo, polkit
	Person   Account `json:"person"`
	User     Account `json:"user"` // the separate user (dun)
	Unit     string  `json:"unit"` // dun-acp
	// Serve is the gateway's arguments (serve --relay …); Updates and
	// Every its update timer.
	Serve   []string      `json:"serve"`
	Updates bool          `json:"updates"`
	Every   time.Duration `json:"every"`
	// Gateway is the dun gateway's home (its DUN_ACP_HOME).
	Gateway string `json:"gateway"`
	// Link is the system pinned (acpsys.ReadLink); nil: not linked yet,
	// only local requests run.
	Link   *acpsys.Link      `json:"link,omitempty"`
	State  acpsys.TrustState `json:"state"`
	Grants []string          `json:"grants,omitempty"`
	Runs   []Run             `json:"runs,omitempty"`
}

// Users looks accounts up.
type Users interface {
	Lookup(name string) (Account, bool, error)
	LookupID(uid int) (Account, error)
}

// Runner runs one command (name and arguments, no shell), with stdin and
// extra environment, and returns its stdout.
type Runner interface {
	Run(env []string, stdin []byte, name string, args ...string) ([]byte, error)
	Has(name string) bool
}

// Env is everything the helper reaches.
type Env struct {
	Root   string // "" or "/" for the machine
	Run    Runner
	Users  Users
	Now    func() time.Time
	Getenv func(string) string
	Euid   int
	Out    io.Writer
	Err    io.Writer
	Stdin  io.Reader
	// Self is this binary (setup copies it to HelperPath).
	Self string
	// Keys are the release keys a build must be signed with (release.RegistryKey).
	Keys string
	// GOOS is the platform (runtime.GOOS).
	GOOS string
}

// P is path p on the machine under the env's root.
func (e *Env) P(p string) string {
	if e.Root == "" || e.Root == "/" {
		return p
	}
	return filepath.Join(e.Root, p)
}

func (e *Env) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Env) run(name string, args ...string) error {
	_, err := e.Run.Run(nil, nil, name, args...)
	if err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func (e *Env) say(format string, a ...any) {
	if e.Err != nil {
		fmt.Fprintf(e.Err, format+"\n", a...)
	}
}

// LoadConfig reads the helper's config (ErrNotInstalled when there is none).
func (e *Env) LoadConfig() (*Config, error) {
	b, err := os.ReadFile(e.P(ConfigPath))
	if os.IsNotExist(err) {
		return nil, ErrNotInstalled
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", ConfigPath, err)
	}
	return &c, nil
}

// SaveConfig writes it, root's and 0600, atomically.
func (e *Env) SaveConfig(c *Config) error {
	if len(c.Runs) > MaxRuns {
		c.Runs = c.Runs[len(c.Runs)-MaxRuns:]
	}
	b, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return err
	}
	return writeFile(e.P(ConfigPath), b, 0o600)
}

func writeFile(p string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Errors.
var (
	ErrNotInstalled = errors.New("the helper is not set up on this machine")
	ErrNotRoot      = errors.New("dun-acp-root runs as root, through its sudoers or polkit rule")
	ErrCaller       = errors.New("only the person who set the helper up may call it")
	ErrDunUser      = errors.New("the separate user may never call the helper")
)

// Caller is the uid that elevated: sudo's SUDO_UID, pkexec's PKEXEC_UID,
// doas's DOAS_USER (a name). -1 when none says.
func (e *Env) Caller() int {
	if s := e.Getenv("SUDO_UID"); s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
	}
	if s := e.Getenv("PKEXEC_UID"); s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
	}
	if s := e.Getenv("DOAS_USER"); s != "" && e.Users != nil {
		if a, ok, err := e.Users.Lookup(s); err == nil && ok {
			return a.UID
		}
	}
	return -1
}

// checkCaller: root, elevated by the person, and not the separate user.
func (e *Env) checkCaller(c *Config) error {
	if e.Euid != 0 {
		return ErrNotRoot
	}
	who := e.Caller()
	if who >= 0 && who == c.User.UID {
		return ErrDunUser
	}
	if who != c.Person.UID {
		return ErrCaller
	}
	return nil
}

// SystemUsers is Users on the machine.
type SystemUsers struct{}

func account(u *user.User) (Account, error) {
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return Account{}, err
	}
	gid, _ := strconv.Atoi(u.Gid)
	return Account{Name: u.Username, UID: uid, GID: gid, Home: u.HomeDir}, nil
}

func (SystemUsers) Lookup(name string) (Account, bool, error) {
	u, err := user.Lookup(name)
	if err != nil {
		var unk user.UnknownUserError
		if errors.As(err, &unk) {
			return Account{}, false, nil
		}
		return Account{}, false, err
	}
	a, err := account(u)
	return a, err == nil, err
}

func (SystemUsers) LookupID(uid int) (Account, error) {
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return Account{}, err
	}
	return account(u)
}

// ExecRunner runs commands for real, with a fixed PATH (the caller's is
// not trusted).
type ExecRunner struct{}

const safePath = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

func (ExecRunner) Run(env []string, stdin []byte, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = append([]string{safePath, "LC_ALL=C"}, env...)
	if stdin != nil {
		cmd.Stdin = strings.NewReader(string(stdin))
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if t := strings.TrimSpace(stderr.String()); t != "" {
			return out, fmt.Errorf("%w: %s", err, lastLine(t))
		}
	}
	return out, err
}

func (ExecRunner) Has(name string) bool {
	for _, d := range strings.Split(strings.TrimPrefix(safePath, "PATH="), ":") {
		if st, err := os.Stat(filepath.Join(d, name)); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return true
		}
	}
	return false
}

func lastLine(s string) string {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}
