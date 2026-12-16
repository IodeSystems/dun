package trust

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A folder the person grants the separate user: the one path a caller
// gives the helper, so it is confined before anything runs.
//
//   - absolute, clean (no "..", no trailing slash), no whitespace, ':' or
//     control characters (a systemd BindPaths= word, an ACL argument);
//   - a directory, inside the person's home (not the home itself), or
//     outside it a directory the person owns that is not a system path;
//   - no symlink anywhere on it, from / down (a link could lead the
//     grant anywhere; give the folder itself);
//   - owned by the person;
//   - not one of the places credentials live (~/.ssh, ~/.gnupg, …,
//     dun-acp's own config): those are never granted.

// Denied are the folders under a home that are never granted (nor
// anything in them), as paths relative to the home.
var Denied = []string{
	".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker", ".password-store",
	".pki", ".mozilla", ".thunderbird", ".netrc", ".git-credentials",
	".config/gcloud", ".config/gh", ".config/google-chrome", ".config/chromium",
	".config/BraveSoftware", ".config/dun-acp", ".config/dun", ".config/op",
	".local/share/keyrings", ".local/share/dun-acp", "Library",
}

// systemDirs are never granted, nor anything under them (outside a home).
var systemDirs = []string{
	"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/libx32",
	"/opt", "/proc", "/root", "/run", "/sbin", "/sys", "/usr", "/var",
	"/System", "/Library", "/Applications", "/private", "/cores",
}

var (
	ErrPathForm    = errors.New("a folder is an absolute path with no '..', spaces, ':' or control characters")
	ErrPathLink    = errors.New("the path goes through a symbolic link: give the folder itself")
	ErrPathOutside = errors.New("only a folder in your home, or one you own outside the system's folders, can be granted")
	ErrPathDenied  = errors.New("that folder holds credentials or dun-acp's own config: it is never granted")
	ErrPathOwner   = errors.New("that folder is not yours")
)

func under(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

func pathForm(p string) error {
	if p == "" || !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" {
		return ErrPathForm
	}
	for _, r := range p {
		if r <= ' ' || r == ':' || r == 0x7f || r == '\\' || r == '"' || r == '\'' || r == '%' || r == '$' {
			return ErrPathForm
		}
	}
	return nil
}

// CheckGrant confines p, a folder to grant to the separate user for the
// person, on the machine under e.Root.
func (e *Env) CheckGrant(c *Config, p string) error {
	if err := pathForm(p); err != nil {
		return err
	}
	home := filepath.Clean(c.Person.Home)
	inHome := under(p, home) && p != home
	if !inHome {
		if p == home {
			return fmt.Errorf("%w (not the whole home: pick a folder in it)", ErrPathOutside)
		}
		for _, d := range systemDirs {
			if under(p, d) {
				return ErrPathOutside
			}
		}
		if under(p, filepath.Clean(c.User.Home)) {
			return ErrPathOutside
		}
		if under(home, p) {
			return ErrPathOutside // a parent of the home
		}
	} else {
		rel := strings.TrimPrefix(p, home+"/")
		for _, d := range Denied {
			if under(rel, d) {
				return ErrPathDenied
			}
		}
	}
	// No link on the way down, and a directory at the end.
	cur := "/"
	for _, part := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(e.P(cur))
		if err != nil {
			if os.IsNotExist(err) {
				return fmt.Errorf("%s does not exist", cur)
			}
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return ErrPathLink
		}
		if cur == p && !st.IsDir() {
			return fmt.Errorf("%s is not a folder", p)
		}
	}
	uid, ok := ownerOf(e.P(p))
	if !ok || uid != c.Person.UID {
		return ErrPathOwner
	}
	return nil
}

// traverse are the folders above p the separate user needs to pass
// through to reach it: those the person owns, from the home (or the first
// one the person owns) down to p's parent.
func (e *Env) traverse(c *Config, p string) []string {
	var out []string
	for d := filepath.Dir(p); d != "/" && d != "."; d = filepath.Dir(d) {
		uid, ok := ownerOf(e.P(d))
		if !ok || uid != c.Person.UID {
			break
		}
		out = append([]string{d}, out...)
		if d == filepath.Clean(c.Person.Home) {
			break
		}
	}
	return out
}

// checkUserFile confines a file the separate user handed the helper (a
// downloaded build): a regular file in its home, reached with no link.
func (e *Env) checkUserFile(c *Config, p string) error {
	if err := pathForm(p); err != nil {
		return err
	}
	home := filepath.Clean(c.User.Home)
	if !under(p, home) || p == home {
		return errors.New("a build is handed over from the separate user's home")
	}
	cur := "/"
	for _, part := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(e.P(cur))
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return ErrPathLink
		}
		if cur == p && !st.Mode().IsRegular() {
			return fmt.Errorf("%s is not a file", p)
		}
	}
	return nil
}
