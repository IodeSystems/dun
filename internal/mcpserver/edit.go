package mcpserver

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/iodesystems/dun/internal/oauth"
)

// The global and project scopes' edits, with no session: `dun mcp
// add|remove|enable|disable` from a shell, and a session's own commands
// (internal/harness's AddServerAt, RemoveServerAt, SetServerOn). dir is the
// project's directory. The session scope is a session's (its sidecar):
// internal/harness.

// ErrNoScope is a scope these edits do not write.
var ErrNoScope = errors.New("want --global or --project")

// PutServerAt saves spec's definition at scope, on: global is the user list
// ($DUN_HOME/mcp.json), project dir's machine state (dun.local.json). A
// mode, instance or tool switch spec leaves empty is kept from the entry it
// replaces. It returns the file written.
func PutServerAt(dir, scope string, spec Spec) (string, error) {
	on := true
	spec.Autostart = &on
	switch scope {
	case ScopeGlobal:
		return PutUserServer(spec)
	case ScopeProject:
		return UpdateLocalServer(dir, spec.ID, func(s *Spec) {
			n := spec
			if n.Via == "" {
				n.Via = s.Via
			}
			if n.Instance == "" {
				n.Instance = s.Instance
			}
			if n.LeanMode == "" {
				n.LeanMode = s.LeanMode
			}
			if n.Tools == nil {
				n.Tools = s.Tools
			}
			if n.Disable == nil {
				n.Disable = s.Disable
			}
			*s = n
		})
	}
	return "", fmt.Errorf("scope %q: %w", scope, ErrNoScope)
}

// SetOnAt sets id's on switch at scope; nil unsets it (project only: the
// global switch is on or off). It returns the file written.
func SetOnAt(dir, scope, id string, on *bool) (string, error) {
	edit := func(s *Spec) { s.Autostart = on }
	switch scope {
	case ScopeGlobal:
		if on == nil {
			return "", fmt.Errorf("the global switch is on or off — it has no unset")
		}
		return UpsertUserServer(id, edit)
	case ScopeProject:
		return UpdateLocalServer(dir, id, edit)
	}
	return "", fmt.Errorf("scope %q: %w", scope, ErrNoScope)
}

// RemoveAt takes id away at scope. Global: its user-list entry, its stored
// login, and its entries in dir's project state (a server some other file
// declares is not removed there). Project: its entries in dir's project
// state. It returns the files changed.
func RemoveAt(dir, scope, id string) ([]string, error) {
	switch scope {
	case ScopeGlobal:
		ok, err := RemoveUserServer(id)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("no server %q in %s — a server from a project's dun.json is removed there", id, UserServersFile())
		}
		_ = os.Remove(filepath.Join(oauth.Dir(), id+".json")) // a token for a server dun no longer knows
		changed := []string{UserServersFile()}
		if dir == "" {
			return changed, nil
		}
		local, err := RemoveLocalServer(dir, id)
		return append(changed, local...), err
	case ScopeProject:
		changed, err := RemoveLocalServer(dir, id)
		if err == nil && len(changed) == 0 {
			return nil, fmt.Errorf("no project entry for %q here", id)
		}
		return changed, err
	}
	return nil, fmt.Errorf("scope %q: %w", scope, ErrNoScope)
}
