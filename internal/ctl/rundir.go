package ctl

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// dun's private dirs (docs/security.md "Session sockets and saved output
// are this user's alone"). Two roots, both made 0700 and checked at every open: a dir, not
// a link, of this uid, no group or other bits. Any other is refused with
// the reason, never used: /tmp is shared, and another user who made a dir
// there first could bind a socket in it, read what dun saves, or swap a
// file for a link.
//
//   - TmpRoot, <temp>/dun-<uid>: what dun writes for a while, of any size.
//     A session's dir (its isolation tmp: job logs, clipped output, the
//     mcpx lib), and under it jobs/, plans/, bg/, mcp/, stdin/, and the
//     TUI's dumps. A disk-backed temp dir: not removed at logout.
//   - SockRoot, $XDG_RUNTIME_DIR/dun, else TmpRoot: sockets only. A tmpfs
//     capped at about 10% of RAM and removed at logout must not hold job
//     output; a socket is small, and its loss at logout is harmless.
//
// A session's dir is <TmpRoot>/<root session id>. Making it with Mkdir
// (ClaimSessionDir) is how a session id is claimed host-wide
// (harness.NewSessionID): two processes making an id in the same second,
// in any workspaces, never get the same one. Its socket is
// <SockRoot>/<id>/ctl.sock (SockDir): in the session dir itself when
// $XDG_RUNTIME_DIR is not set.
//
// Socket paths stay under MaxSockPath (104, macOS's limit):
// "/dun-<uid>/<id>/ctl.sock" is at most 49 bytes (a 10-digit uid, a
// 24-byte device-made id), so a temp dir of up to MaxRunBase bytes fits.
// macOS's /var/folders/xx/<28 chars>/T is 46. A longer one falls back to
// $DUN_HOME/run/<id>.sock (harness ctlPaths).

// MaxRunBase is the longest temp dir (or $XDG_RUNTIME_DIR) whose session
// sockets fit in MaxSockPath.
const MaxRunBase = MaxSockPath - len("/dun-4294967295/20060102-150405-abcdefgh/ctl.sock")

// TmpRoot is <temp>/dun-<uid>; not made.
func TmpRoot() string {
	return filepath.Join(os.TempDir(), "dun-"+strconv.Itoa(os.Getuid()))
}

// xdgRoot is $XDG_RUNTIME_DIR/dun, "" when that is not set.
func xdgRoot() string {
	if x := os.Getenv("XDG_RUNTIME_DIR"); x != "" && filepath.IsAbs(x) {
		return filepath.Join(x, "dun")
	}
	return ""
}

// SockRoot is $XDG_RUNTIME_DIR/dun, else TmpRoot; not made.
func SockRoot() string {
	if x := xdgRoot(); x != "" {
		return x
	}
	return TmpRoot()
}

// sockRoots are the socket roots a reader tries (SockPaths), SockRoot
// first: its environment may lack the $XDG_RUNTIME_DIR its engine had.
func sockRoots() []string {
	if x := xdgRoot(); x != "" {
		return []string{x, TmpRoot()}
	}
	return []string{TmpRoot()}
}

// RunDirs are the private roots a reader of dun's saved files looks in
// (an image the gateway serves, acpgw): TmpRoot, and $XDG_RUNTIME_DIR/dun
// when set.
func RunDirs() []string {
	if x := xdgRoot(); x != "" {
		return []string{TmpRoot(), x}
	}
	return []string{TmpRoot()}
}

// PrivateDir is the one maker of dun's private dirs: root, then each of
// sub below it, each made 0700 if missing and checked (CheckPrivateDir).
// root is TmpRoot or SockRoot; TmpDir and the session dir functions call
// it.
func PrivateDir(root string, sub ...string) (string, error) {
	d := root
	for i, s := range append([]string{""}, sub...) {
		if i > 0 {
			if s == "" || s == "." || s == ".." || strings.ContainsRune(s, filepath.Separator) {
				return "", fmt.Errorf("private dir %q: not one name", s)
			}
			d = filepath.Join(d, s)
		}
		if err := os.Mkdir(d, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		if err := CheckPrivateDir(d); err != nil {
			return "", fmt.Errorf("refused: %w", err)
		}
	}
	return d, nil
}

// TmpDir is PrivateDir under TmpRoot: TmpDir("jobs", id) is
// <temp>/dun-<uid>/jobs/<id>, made and checked.
func TmpDir(sub ...string) (string, error) { return PrivateDir(TmpRoot(), sub...) }

// CheckPrivateDir refuses a path that is not a directory of this uid with
// no group or other bits; a symlink is refused, never followed.
func CheckPrivateDir(d string) error {
	fi, err := os.Lstat(d)
	if err != nil {
		return err
	}
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("%s: a symlink", d)
	case !fi.IsDir():
		return fmt.Errorf("%s: not a directory", d)
	case !OwnedByMe(fi):
		return fmt.Errorf("%s: owned by another user", d)
	case fi.Mode().Perm()&0o077 != 0:
		return fmt.Errorf("%s: mode %04o, not 0700", d, fi.Mode().Perm())
	}
	return nil
}

// rootID is the root session's id of session: a child's (<id>.subN) is
// its root's.
func rootID(session string) string {
	if i := strings.Index(session, ".sub"); i > 0 {
		return session[:i]
	}
	return session
}

// SessionDir is session's dir, <TmpRoot>/<root id> (a child's is its
// root's); not made.
func SessionDir(session string) string { return filepath.Join(TmpRoot(), rootID(session)) }

// ClaimSessionDir makes session's dir with an exclusive Mkdir: an error
// wrapping os.ErrExist when it is there (the id is taken on this host).
func ClaimSessionDir(session string) (string, error) {
	if _, err := PrivateDir(TmpRoot()); err != nil {
		return "", err
	}
	d := SessionDir(session)
	if err := os.Mkdir(d, 0o700); err != nil {
		return "", err
	}
	return d, nil
}

// OpenSessionDir is session's dir, made if missing (a resume after a
// reboot, a device-made id) and checked.
func OpenSessionDir(session string) (string, error) {
	return PrivateDir(TmpRoot(), rootID(session))
}

// SockDir is the dir of session's socket, <SockRoot>/<root id>; not made.
// It is SessionDir when $XDG_RUNTIME_DIR is not set.
func SockDir(session string) string { return filepath.Join(SockRoot(), rootID(session)) }

// MkSockDir is SockDir, made and checked.
func MkSockDir(session string) (string, error) {
	return PrivateDir(SockRoot(), rootID(session))
}

// legacySessionDir is where an engine before v0.27 put session's dir:
// <temp>/dun-<id>, in the shared temp dir. Readers look there for one
// release (SockPaths): an engine started by v0.26 keeps its socket there
// until it ends. Remove after v0.27.x.
func legacySessionDir(session string) string {
	return filepath.Join(os.TempDir(), "dun-"+rootID(session))
}

// OwnLegacyDir reports whether d, a dir an engine before v0.27 used in the
// shared temp dir, may be read: a dir, not a link, of this uid, not
// writable by others. A reader of an old path asks this first. Remove
// after v0.27.x.
func OwnLegacyDir(d string) bool {
	fi, err := os.Lstat(d)
	return err == nil && fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 && OwnedByMe(fi) && fi.Mode().Perm()&0o002 == 0
}

// MaxHomeSock is the longest unix socket path bind accepts here: sun_path
// less its NUL, 108 bytes on Linux, 104 on macOS and the BSDs.
func MaxHomeSock() int {
	if runtime.GOOS == "linux" {
		return 107
	}
	return 103
}

// HomeSocket is a $DUN_HOME socket's path (dund's, its mcp socket):
// <home>/<name>.sock, or when that is over MaxHomeSock,
// <name>-<hash of home>.sock in $XDG_RUNTIME_DIR, else in TmpRoot (made
// and checked by the server, MkHomeSocketDir). Not in the shared temp dir:
// another user could bind that name first.
func HomeSocket(home, name string) string {
	p := filepath.Join(home, name+".sock")
	if len(p) <= MaxHomeSock() {
		return p
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = TmpRoot()
	}
	return filepath.Join(dir, homeSockName(home, name))
}

func homeSockName(home, name string) string {
	sum := sha256.Sum256([]byte(home))
	return name + "-" + hex.EncodeToString(sum[:6]) + ".sock"
}

// HomeSocketPaths are where a reader looks for a $DUN_HOME socket:
// HomeSocket, then, for a long home with no $XDG_RUNTIME_DIR, the shared
// temp dir a server before v0.27 bound in. Remove the second after
// v0.27.x.
func HomeSocketPaths(home, name string) []string {
	p := HomeSocket(home, name)
	out := []string{p}
	if filepath.Dir(p) == TmpRoot() {
		out = append(out, filepath.Join(os.TempDir(), homeSockName(home, name)))
	}
	return out
}

// MkHomeSocketDir makes and checks TmpRoot when sock is in it (a long
// home's socket with no $XDG_RUNTIME_DIR); a server calls it before it
// binds.
func MkHomeSocketDir(sock string) error {
	if filepath.Dir(sock) != TmpRoot() {
		return nil
	}
	_, err := PrivateDir(TmpRoot())
	return err
}
