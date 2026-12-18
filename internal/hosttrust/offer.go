package hosttrust

// The move's offer (docs/dun-acp.md "Moving a paired host in place"): the
// folders a moved home's sessions used, offered as pending folder-grant
// runs. The move carries the gateway home and its session logs and grants
// nothing itself — each folder the sessions used is offered as a run the
// person approves in the window, offered not automatic.

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/iodesystems/agentkit/trust"
)

// SessionFolders are the folders the gateway home's sessions used: the
// cwd of each session log's header (<home>/logs/<agent>/<id>.jsonl, its
// first line; acpgw's logHeader). Distinct and sorted; a home whose logs
// name none has none.
func SessionFolders(home string) []string {
	seen := map[string]bool{}
	var out []string
	agents, _ := os.ReadDir(filepath.Join(home, "logs"))
	for _, a := range agents {
		if !a.IsDir() {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(home, "logs", a.Name()))
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".jsonl") {
				continue
			}
			cwd := logHeaderCwd(filepath.Join(home, "logs", a.Name(), f.Name()))
			if cwd == "" || !filepath.IsAbs(cwd) || seen[cwd] {
				continue
			}
			seen[cwd] = true
			out = append(out, cwd)
		}
	}
	sort.Strings(out)
	return out
}

// logHeaderCwd is the cwd of a session log's first line ("" when the log
// holds no header, or no cwd in it).
func logHeaderCwd(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	line, err := bufio.NewReader(io.LimitReader(f, 1<<16)).ReadBytes('\n')
	if len(line) == 0 && err != nil {
		return ""
	}
	var h struct {
		Version int    `json:"dunacpLog"`
		Cwd     string `json:"cwd,omitempty"`
	}
	if json.Unmarshal(line, &h) != nil || h.Version != 1 {
		return ""
	}
	return h.Cwd
}

// OfferSessionFolders offers each folder the home's sessions used — one
// run per distinct folder — as a pending folder-grant run: the person
// approves it in the window like any asked run, and the offer grants
// nothing itself (no ACL, no BindPaths line, no queued run). A folder
// already granted (what the machine says under machineRoot, "" is /) or
// already asked — pending, decided or expired, a run of any state counts
// as offered — is offered never again; a folder the grant rules refuse
// (CheckFolderForm) is skipped: it cannot be granted, and the person adds
// a folder by hand.
func (s *Service) OfferSessionFolders(ctx context.Context, machineRoot string) ([]RunView, error) {
	folders := SessionFolders(s.home)
	if len(folders) == 0 {
		return nil, nil
	}
	granted := map[string]bool{}
	for _, f := range ReadMachine(machineRoot, s.Setup.Unit).Folders {
		granted[f] = true
	}
	rs, err := s.a.List(ctx, trust.Filter{Kind: trust.KindRun})
	if err != nil {
		return nil, err
	}
	sc, ok := ByName("folder-grant.sh")
	asked := map[string]bool{}
	if ok {
		for _, r := range rs {
			if r.Run != nil && r.Run.ScriptSHA256 == sc.SHA256 && len(r.Run.Args) >= 3 {
				asked[r.Run.Args[2]] = true
			}
		}
	}
	var out []RunView
	for _, folder := range folders {
		if granted[folder] || asked[folder] {
			continue
		}
		st, err := s.StepFor("grant", folder)
		if err != nil {
			continue // not grantable by the script's rules
		}
		v, err := s.Ask(ctx, st, nil)
		if err != nil {
			return out, err
		}
		out = append(out, v)
	}
	return out, nil
}
