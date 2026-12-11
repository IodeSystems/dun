package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/project"
)

// `dun project` (or `dun projects`): manage the project registry.
//
// A directory's project is its group's, else its repo's (by root commit),
// else its path's (internal/project/identity.go). Sessions, memory and
// settings are keyed by the project's id, so a moved clone keeps its state;
// relink gives state back to a directory nothing resolves to it from.

const projectsHelp = `dun project — the project registry

  dun project [list]           list registered projects (id, path)
  dun project list --orphaned  projects no directory resolves to any more
  dun project relink <old> <new>
                               give project <old> (an id, or the path it was
                               registered for) to directory <new>, or rename
                               it to id <new>; refused while dund runs, and
                               when <new> already holds state
  dun project relink <old> <new> --merge
                               as above, but when <new> already holds state
                               <old>'s files move into it where the names do
                               not collide; a name that collides is reported
                               rather than overwritten, and stays where it was
  dun project group <dir> <name>
                               put <dir> and what is below it in group <name>
  dun project group <dir> --clear
                               take <dir> out of its group
  dun project groups           list groups and their directories
  dun project forget <id>      remove a registry entry (sessions and memory stay)
  dun project re-point <id> <new-path>
                               move an entry's path to a new location

A directory is found by its group, then its git repo's root commit, then its
path. A moved clone keeps its project; two clones of one repo share it, each
keeping its own switches, file grants and session worktrees.`

// dundRunning is the pid of a live dund; a test replaces it.
var dundRunning = func() (int, bool) { return dundcli.Running(dunconfig.DunHome()) }

func projectsCmd(args []string, out, errw io.Writer) int {
	n := len(args)
	switch {
	case n == 0 || n == 1 && args[0] == "list":
		return projectsList(out)
	case n == 2 && args[0] == "list" && args[1] == "--orphaned":
		return projectsOrphaned(out, errw)
	case args[0] == "-h" || args[0] == "--help" || args[0] == "help":
		fmt.Fprint(out, projectsHelp)
		return 0
	case args[0] == "forget" && n == 2:
		return projectsForget(args[1], out, errw)
	case args[0] == "re-point" && n == 3:
		return projectsRepoint(args[1], args[2], out, errw)
	case args[0] == "relink" && n == 3:
		return projectsRelink(args[1], args[2], false, out, errw)
	case args[0] == "relink" && n == 4 && args[3] == "--merge":
		return projectsRelink(args[1], args[2], true, out, errw)
	case args[0] == "relink" && n == 4:
		fmt.Fprintln(errw, "dun project relink: unknown argument "+args[3])
		fmt.Fprint(errw, projectsHelp)
		return 2
	case args[0] == "group" && n == 3:
		name := args[2]
		if name == "--clear" {
			name = ""
		}
		return projectsGroup(args[1], name, out, errw)
	case args[0] == "groups" && n == 1:
		return projectsGroups(out, errw)
	case n < 3 && (args[0] == "forget" || args[0] == "re-point" || args[0] == "relink" || args[0] == "group"):
		fmt.Fprintln(errw, "dun project: missing argument")
		fmt.Fprint(errw, projectsHelp)
		return 2
	default:
		fmt.Fprintln(errw, "dun project: unknown subcommand")
		fmt.Fprint(errw, projectsHelp)
		return 2
	}
}

func projectsList(out io.Writer) int {
	entries, err := project.List()
	if err != nil {
		fmt.Fprintln(out, "dun project:", err)
		return 1
	}
	if len(entries) == 0 {
		fmt.Fprintln(out, "no projects registered")
		return 0
	}
	for _, e := range entries {
		if _, err := os.Stat(e.Source); os.IsNotExist(err) {
			fmt.Fprintf(out, "%s  %s  (moved)\n", e.ID, e.Source)
		} else {
			fmt.Fprintf(out, "%s  %s\n", e.ID, e.Source)
		}
	}
	return 0
}

func projectsOrphaned(out, errw io.Writer) int {
	orphans, err := project.Orphans()
	if err != nil {
		fmt.Fprintln(errw, "dun project:", err)
		return 1
	}
	if len(orphans) == 0 {
		fmt.Fprintln(out, "no orphaned projects")
		return 0
	}
	for _, o := range orphans {
		fmt.Fprintf(out, "%s  %s  (%s)\n", o.ID, orDash(o.Source), o.Why)
	}
	fmt.Fprintln(out, "\ndun project relink <id> <dir> gives one back to a directory.")
	return 0
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func projectsForget(id string, out, errw io.Writer) int {
	if err := project.Forget(id); err != nil {
		fmt.Fprintln(errw, "dun project forget:", err)
		return 1
	}
	fmt.Fprintf(out, "forgotten %s (state left in place)\n", id)
	return 0
}

func projectsRepoint(id, newPath string, out, errw io.Writer) int {
	if err := project.Repoint(id, newPath); err != nil {
		fmt.Fprintln(errw, "dun project re-point:", err)
		return 1
	}
	fmt.Fprintf(out, "re-pointed %s → %s\n", id, project.RealPath(newPath))
	return 0
}

// projectsRelink refuses while dund runs: it holds an id's rag indexes
// open, and its sessions hold the id. With merge, a target that already
// holds state takes the source's files where the names do not collide.
func projectsRelink(old, target string, merge bool, out, errw io.Writer) int {
	if pid, up := dundRunning(); up {
		fmt.Fprintf(errw, "dun project relink: dund is running (pid %d) and holds project ids; stop it (kill %d), relink, and the next dun starts it again\n", pid, pid)
		return 1
	}
	var (
		res *project.RelinkResult
		err error
	)
	if merge {
		res, err = project.RelinkMerge(old, target)
	} else {
		res, err = project.Relink(old, target)
	}
	if err != nil {
		fmt.Fprintln(errw, "dun project relink:", err)
		return 1
	}
	if res.Dir != "" {
		fmt.Fprintf(out, "relinked %s → %s\n", res.From, res.Dir)
	} else if merge {
		// A merge's Moved holds the files that moved, not the store dirs.
		fmt.Fprintf(out, "relinked %s → %s (%d files moved)\n", res.From, res.To, len(res.Moved))
	} else {
		fmt.Fprintf(out, "relinked %s → %s (%d stores moved)\n", res.From, res.To, len(res.Moved))
	}
	if res.Dropped != "" {
		fmt.Fprintf(out, "%s had nothing in it and is gone\n", res.Dropped)
	}
	for _, c := range res.Collisions {
		fmt.Fprintf(out, "%s kept in the source store (name already taken in %s)\n", c, res.To)
	}
	return 0
}

func projectsGroup(dir, name string, out, errw io.Writer) int {
	msg, err := project.Assign(dir, name)
	if err != nil {
		fmt.Fprintln(errw, "dun project group:", err)
		return 1
	}
	fmt.Fprintln(out, msg)
	return 0
}

func projectsGroups(out, errw io.Writer) int {
	gs, err := project.Groups()
	if err != nil {
		fmt.Fprintln(errw, "dun project groups:", err)
		return 1
	}
	if len(gs) == 0 {
		fmt.Fprintln(out, "no groups")
		return 0
	}
	for _, g := range gs {
		fmt.Fprintf(out, "%s  %s\n", g.Name, orDash(g.ID))
		for _, d := range g.Dirs {
			fmt.Fprintf(out, "  %s\n", filepath.Clean(d))
		}
	}
	return 0
}
