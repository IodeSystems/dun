package project

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
)

// Groups: directories a person puts in one project by name, ahead of their
// repo's or their path's (identity.go). An assignment covers the directory
// and everything below it. A new group takes the project of the directory
// it is first assigned to when that is a checkout or a plain directory; one
// assigned inside a repo (a monorepo part) starts a project of its own.

// Group is a named project and the directories assigned to it.
type Group struct {
	Name string
	ID   string // "" until a directory in it is used
	Dirs []string
}

// Assign puts dir in group name, or takes it out of its group when name is
// "". It returns what to say. Two states are not merged: a directory whose
// own project holds state leaves that state where it is.
func Assign(dir, name string) (string, error) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", fmt.Errorf("dun: %s is not a directory", dir)
	}
	if name != "" && Slug(name) != name {
		return "", fmt.Errorf("dun: a group name is lower-case letters, digits, '-', '_' and '.': %q", name)
	}
	d := RealPath(dir)
	var msg string
	err := update(func(reg *registry) error {
		if name == "" {
			cur := reg.Groups[d]
			if cur == "" {
				return fmt.Errorf("dun: %s is not assigned to a group", d)
			}
			r := reg.resolve(d)
			delete(reg.Groups, d)
			if !r.part && reg.Projects[r.source] == r.id {
				delete(reg.Projects, r.source)
			}
			msg = fmt.Sprintf("%s left group %s; the group's state stays with it (%s)", d, cur, orNew(r.id))
			return nil
		}
		if reg.Groups[d] == name {
			return fmt.Errorf("dun: %s is already in group %s", d, name)
		}
		before := reg.resolve(d)
		reg.Groups[d] = name
		after := reg.resolve(d)
		k := groupKey(name)
		switch gid := reg.Keys[k]; {
		case gid == "" && !after.part && before.id != "":
			reg.Keys[k] = before.id
			msg = fmt.Sprintf("group %s is project %s, %s's", name, before.id, d)
		case gid == "":
			msg = fmt.Sprintf("group %s: a new project, made when %s is first used", name, d)
		default:
			msg = fmt.Sprintf("%s joins group %s (%s)", d, name, gid)
			if !after.part && before.id != "" && before.id != gid {
				if hasState(before.id) {
					msg += fmt.Sprintf("; the state it had stays under %s, not merged", before.id)
				}
				reg.Projects[after.source] = gid
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return msg + " (sessions started from now)", nil
}

func orNew(id string) string {
	if id == "" {
		return "none yet"
	}
	return id
}

// Groups is every group, by name. It creates nothing.
func Groups() ([]Group, error) {
	reg, err := readRegistry()
	if err != nil {
		return nil, err
	}
	by := map[string]*Group{}
	get := func(name string) *Group {
		if by[name] == nil {
			by[name] = &Group{Name: name, ID: reg.Keys[groupKey(name)]}
		}
		return by[name]
	}
	for k := range reg.Keys {
		if isGroupKey(k) {
			get(keyName(k))
		}
	}
	for d, name := range reg.Groups {
		g := get(name)
		g.Dirs = append(g.Dirs, d)
	}
	out := make([]Group, 0, len(by))
	for _, g := range by {
		slices.Sort(g.Dirs)
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return strings.Compare(out[i].Name, out[j].Name) < 0 })
	return out, nil
}
