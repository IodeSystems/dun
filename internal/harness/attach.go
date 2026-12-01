package harness

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// Attached indexes (plan item 20): index a directory once, and let many
// sessions read it.
//
// raglit's daemon is shared, so an index one project fills serves every
// session that names it. `/rag watch <dir> [--index N]` has raglit watch
// a directory into an index of this project (raglit keeps it fresh; dun only
// reads it). `/rag attach <index>` adds it to what this session's search
// reads: the model's search and get calls that name no index, and the
// proactive search (turn.before).
//
// An index is "project:index", a bare index being this project's. Each scope
// — the session's .mcp.json, the project's dun.local.json, the global
// mcp.json, under the extension's server id — may switch it on (attach) or
// off (detach), and the nearest scope that names it decides, as /mcp's
// switches do (USER 2026-10-28: /rag). Unset everywhere, this project's own
// indexes are on and every other one off.
//
// With another project's index on, the search's `index` argument is
// "<own>:*,<project>:<index>,…" (raglit's read selector: its own indexes,
// plus one named index of any project). With one of its own off, "<own>:*"
// becomes its own indexes named one by one, less those (the list is
// raglit's, cached: ownIndexes).
//
// raglit expands "all" only as the WHOLE selector (nsReadSelector, raglit
// namespace.go), so a list of its own drops the `shared` namespaces of
// raglit's project config while it is in force — an explicit selector is
// exactly what makes the list explicit. There is no in-list token meaning
// "the default set" in the raglit this pins, so the shared namespaces are
// read out of raglit's config.json (sharedNamespaces) and added to the list
// as "<ns>:*" tokens, which nsResolveToken resolves. A raglit that takes
// the default-set token (detected from its --help, raglitCaps) gets the
// token in place of "<own>:*" and the per-namespace additions are left to
// it.

// attachName is what an attachment may be once qualified.
// ":<index>" is a global index (raglit 359f049).
var attachName = regexp.MustCompile(`^[a-z0-9_-]*:[a-z0-9_-]+$`)

// qualifyAttach is index as stored: lowercased, "<own>:" in front of a bare
// name. An error names what is wrong with it.
func qualifyAttach(own, index string) (string, error) {
	index = strings.ToLower(strings.TrimSpace(index))
	if !strings.Contains(index, ":") {
		index = own + ":" + index
	}
	if !attachName.MatchString(index) {
		return "", fmt.Errorf("index %q: want <index> or <project>:<index> (letters, digits, - and _)", index)
	}
	return index, nil
}

// argValue is the value of --name (or --name=v, -name) in args, or "".
func argValue(args []string, name string) string {
	for i, a := range args {
		k, v, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || k != name {
			continue
		}
		if hasValue {
			return v
		}
		if i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// ownProject is the project namespace a server's search reads as its own:
// its --project, else the workspace's corpus name ({{project}}).
func (h *Harness) ownProject(s mcpserver.Server) string {
	if p := strings.TrimSpace(argValue(s.Args, "project")); p != "" {
		return strings.ToLower(p)
	}
	return mcpserver.RaglitProject(h.cfg.Workspace)
}

// AttachName is index as server id stores an attachment: "<own>:index" for a
// bare name; index as given when it does not qualify.
func (h *Harness) AttachName(id, index string) string {
	s, err := h.knownServer(id)
	if err != nil {
		return index
	}
	if name, err := qualifyAttach(h.ownProject(s), index); err == nil {
		return name
	}
	return index
}

// Attachment is one attached index and the scopes it is attached at.
type Attachment struct {
	Index  string
	Scopes []string
}

// Attachments are server id's attached indexes, with their scopes.
func (h *Harness) Attachments(id string) ([]Attachment, error) {
	s, err := h.knownServer(id)
	if err != nil {
		return nil, err
	}
	var out []Attachment
	for _, a := range s.Attach {
		at := Attachment{Index: a}
		for _, sc := range []struct {
			name string
			list []string
		}{{mcpserver.ScopeSession, s.Scopes.AttachSession}, {mcpserver.ScopeProject, s.Scopes.AttachProject}, {mcpserver.ScopeGlobal, s.Scopes.AttachGlobal}} {
			for _, x := range sc.list {
				if x == a {
					at.Scopes = append(at.Scopes, sc.name)
					break
				}
			}
		}
		out = append(out, at)
	}
	return out, nil
}

// AttachIndex attaches (on) or detaches (off) index for server id's search
// at scope (SetIndex).
func (h *Harness) AttachIndex(ctx context.Context, id, index, scope string, on bool) (string, string, bool, error) {
	return h.SetIndex(ctx, id, index, scope, &on)
}

// SetIndex switches index on or off for server id's search at scope, or
// unsets it there (nil). It returns the index as stored, the file written
// ("" when nothing changed or the session is in memory) and whether it
// changed. The model's tools and the proactive search follow at once.
func (h *Harness) SetIndex(ctx context.Context, id, index, scope string, on *bool) (string, string, bool, error) {
	e, ok := h.extension(id)
	if !ok || e.Roles.Search == nil {
		return "", "", false, fmt.Errorf("%s has no search role to attach an index to", id)
	}
	s, err := h.knownServer(id)
	if err != nil {
		return "", "", false, err
	}
	name, err := qualifyAttach(h.ownProject(s), index)
	if err != nil {
		return "", "", false, err
	}
	var att, det []string
	switch scope {
	case mcpserver.ScopeGlobal:
		att, det = s.Scopes.AttachGlobal, s.Scopes.DetachGlobal
	case mcpserver.ScopeProject:
		att, det = s.Scopes.AttachProject, s.Scopes.DetachProject
	case mcpserver.ScopeSession:
		att, det = s.Scopes.AttachSession, s.Scopes.DetachSession
	default:
		return "", "", false, fmt.Errorf("scope %q: want global, project or session", scope)
	}
	without := func(l []string) []string {
		var out []string
		for _, a := range l {
			if a != name {
				out = append(out, a)
			}
		}
		return out
	}
	nextAtt, nextDet := without(att), without(det)
	switch {
	case on != nil && *on:
		nextAtt = append(nextAtt, name)
	case on != nil:
		nextDet = append(nextDet, name)
	}
	if slices.Equal(nextAtt, att) && slices.Equal(nextDet, det) {
		return name, "", false, nil
	}
	set := func(a, d *[]string) { *a, *d = nextAtt, nextDet }
	path, err := h.writeScope(id, scope,
		func(sp *mcpserver.Spec) { set(&sp.Attach, &sp.Detach) },
		func(sp *mcpserver.Spec) { set(&sp.Attach, &sp.Detach) },
		func(ss *mcpserver.SessionServer) { set(&ss.Attach, &ss.Detach) })
	if err != nil {
		return name, "", false, err
	}
	return name, path, true, h.reloadServers(ctx, true, nil)
}

// WatchDir has server id's index CLI (roles.index.cli) watch dir into index
// of this project: raglit's `watch DIR --index NAME`, which creates the index,
// records the root in raglit's config and queues what it has not seen. It
// returns the index and the CLI's output. A relative dir is the workspace's;
// index "" is the directory's name.
func (h *Harness) WatchDir(ctx context.Context, id, dir, index string) (string, string, error) {
	e, ok := h.extension(id)
	if !ok || e.Roles.Index == nil || e.Roles.Index.CLI == "" {
		return "", "", fmt.Errorf("%s has no index CLI to watch a directory with", id)
	}
	s, err := h.knownServer(id)
	if err != nil {
		return "", "", err
	}
	dir = absPath(dir, h.cfg.Workspace)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", "", fmt.Errorf("%s is not a directory", dir)
	}
	if index == "" {
		index = mcpserver.NormalizeProject(filepath.Base(dir))
	}
	// raglit's spelling of the name (NormalizeIndexName), so the name
	// reported is the one to attach.
	index = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			return r
		}
		return -1
	}, strings.ToLower(index))
	if index == "" {
		return "", "", fmt.Errorf("an index name is letters, digits, - and _")
	}
	out, err := h.runIndexCLI(ctx, e, s, []string{"watch", dir, "--index", index})
	return index, out, err
}

// ownIdxCache is a project's own indexes, as raglit listed them, by project:
// what a selector names one by one when one of them is switched off.
// Listing runs the index CLI (seconds), so it never runs under the lock a
// tool rebuild holds: a miss starts it in the background and the rebuild
// after it uses the list.
var ownIdxCache, ownIdxListing sync.Map // project → []string ("project:index"); project → listing now

// noteOwnIndexes caches own's indexes from a listing.
func noteOwnIndexes(own string, rows []raglitIndexRow) {
	var idx []string
	for _, r := range rows {
		if strings.ToLower(r.Project) == own && r.Index != "" {
			idx = append(idx, own+":"+strings.ToLower(r.Index))
		}
	}
	ownIdxCache.Store(own, idx)
}
