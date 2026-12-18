package hosttrust

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/trust"
)

// The person's logins and keys stay the person's, and the move offers the
// sessions' folders (docs/dun-acp.md "Moving a paired host in place"; the
// spec "the person's MCP logins, provider keys stay the person's / the
// window says what to log in again / each folder the host's sessions used
// is offered as an approved run, offered not automatic").
//
// The move carries the gateway home only: the person's MCP logins
// ($DUN_HOME/oauth/<id>.json) and provider keys ($DUN_HOME/config.json)
// are in their own dun home and stay put — the moved home holds no token
// or key material. The window says what to log in again (HostSecurity's
// "do not carry over" line, desk's hostsec.test.tsx). Each folder the
// moved home's session logs name is offered as a pending folder-grant
// run, once; the move itself grants nothing — no ACL, no BindPaths line,
// no queued run — and a home with no sessions is offered nothing.
func TestTheMoveLeavesThePersonsLoginsAndOffersFolderGrants(t *testing.T) {
	ctx := context.Background()

	// --- The move: the gateway home moves; the person's logins do not. ---
	r := newRig(t, "Linux")
	r.mkdir("/etc/sudoers.d")
	bin := t.TempDir()
	for _, n := range []string{"trust", "dun-acp"} {
		if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	scripts := t.TempDir()
	if err := WriteScripts(scripts); err != nil {
		t.Fatal(err)
	}
	init := `{"host_key":"/etc/trust/host.key","host":"box","names":["box"],"link_key":"` + strings.Repeat("ab", 32) + `","fingerprint":"f"}`
	r.shim("trust", `[ "$*" = "exec --init --json" ] && echo '`+init+`'`)
	r.shim("runuser", `case "$*" in *" trust link "*) echo '{"url":"unix:///var/lib/dun/.config/dun-acp/trust.sock"}' ;; esac`)
	// The host, paired, running as its person: its gateway home with the
	// sessions' logs, and the person's logins and keys in their own dun
	// home ($DUN_HOME, ~/.dun — not the gateway home).
	r.write("/home/carl/.config/dun-acp/hosts.json", `{"box":{"name":"box"}}`)
	r.write("/home/carl/.config/dun-acp/trust-link.key", strings.Repeat("cd", 32)+"\n")
	for sid, cwd := range map[string]string{"s1": "/home/carl/src/proj-a", "s2": "/home/carl/src/proj-b", "s3": "/home/carl/src/proj-a"} {
		r.write("/home/carl/.config/dun-acp/logs/dun/"+sid+".jsonl", `{"dunacpLog":1,"sessionId":"`+sid+`","cwd":"`+cwd+`"}`+"\n")
	}
	r.write("/home/carl/.dun/oauth/github.json", `{"token":"gho_the_persons"}`)
	r.write("/home/carl/.dun/config.json", `{"provider":{"key":"sk_the_persons"}}`)

	args := []string{"--person", "carl", "--user", "dun", "--trust", filepath.Join(bin, "trust"),
		"--dun-acp", filepath.Join(bin, "dun-acp"), "--scripts", scripts}
	if out, ok := r.run(filepath.Join(scripts, "trust-setup.sh"), append(append([]string{}, args...),
		"--move-home", "/home/carl/.config/dun-acp", "--", "serve", "--relay", "https://app.example")...); !ok {
		t.Fatal(out)
	}
	// The sessions moved with the home.
	for _, f := range []string{"hosts.json", "trust-link.key", "logs/dun/s1.jsonl", "logs/dun/s2.jsonl", "logs/dun/s3.jsonl"} {
		if _, err := os.Stat(r.path("/var/lib/dun/.config/dun-acp/" + f)); err != nil {
			t.Errorf("%s did not move: %v", f, err)
		}
	}
	// The person's logins and keys stay the person's: the move moved only
	// the gateway home, so the moved home holds no token or key material,
	// and the person's files are untouched where they were.
	if _, err := os.Stat(r.path("/var/lib/dun/.config/dun-acp/oauth")); err == nil {
		t.Error("the moved home holds an oauth folder: the person's logins were carried")
	}
	if _, err := os.Stat(r.path("/var/lib/dun/.config/dun-acp/config.json")); err == nil {
		t.Error("the moved home holds dun's config: the person's keys were carried")
	}
	if got := r.read("/home/carl/.dun/oauth/github.json"); got != `{"token":"gho_the_persons"}` {
		t.Errorf("the person's MCP login did not stay put: %q", got)
	}
	if got := r.read("/home/carl/.dun/config.json"); got != `{"provider":{"key":"sk_the_persons"}}` {
		t.Errorf("the person's provider key did not stay put: %q", got)
	}
	// The move grants nothing by itself: no ACL, no folder-grant run, no
	// BindPaths line.
	for _, w := range r.calls() {
		if strings.Contains(w, "setfacl") || strings.Contains(w, "folder-grant") {
			t.Errorf("the move granted a folder: %s", w)
		}
	}
	if got := r.read("/etc/systemd/system/dun-acp.service.d/grants.conf"); strings.Contains(got, "BindPaths=") {
		t.Errorf("the move wrote a BindPaths line: %q", got)
	}

	// --- The offer: each folder the moved sessions used, pending, once. ---
	// Where the moved home lands: a linked gateway home with those session
	// logs. The offer runs there and offers each distinct folder as a
	// pending run — for the person to approve, nothing approved itself.
	f := newFixture(t)
	writeSessionLogs(t, f.home, map[string]string{"s1": "/home/carl/src/proj-a", "s2": "/home/carl/src/proj-b", "s3": "/home/carl/src/proj-a"})
	s := f.open(t)
	mroot := t.TempDir() // the machine's /etc: nothing granted yet
	offered, err := s.OfferSessionFolders(ctx, mroot)
	if err != nil {
		t.Fatal(err)
	}
	if len(offered) != 2 {
		t.Fatalf("offered %+v: want the two distinct folders, once each", offered)
	}
	for i, want := range []string{"/home/carl/src/proj-a", "/home/carl/src/proj-b"} {
		v := offered[i]
		if v.State != trust.StatePending || v.Script != "folder-grant.sh" || len(v.Args) < 3 || v.Args[2] != want {
			t.Errorf("offer %d: %+v", i, v)
		}
	}
	if ents, _ := os.ReadDir(f.queue); len(ents) != 0 {
		t.Errorf("an offer was approved by itself: %v", ents)
	}
	if runs, err := s.Runs(ctx, nil); err != nil || len(runs) != 2 {
		t.Errorf("the store's runs: %+v %v", runs, err)
	}
	// Offering again offers nothing: each folder is offered once, and the
	// run beside it covers it after.
	if again, err := s.OfferSessionFolders(ctx, mroot); err != nil || len(again) != 0 {
		t.Errorf("offered again: %+v %v", again, err)
	}
	// A folder already granted is offered nothing.
	g := newFixture(t)
	writeSessionLogs(t, g.home, map[string]string{"s1": "/home/carl/src/proj-a"})
	gs := g.open(t)
	gr := t.TempDir()
	if err := os.MkdirAll(filepath.Join(gr, "etc/systemd/system/dun-acp.service.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gr, "etc/systemd/system/dun-acp.service.d/grants.conf"), []byte("[Service]\nBindPaths=/home/carl/src/proj-a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if offered, err := gs.OfferSessionFolders(ctx, gr); err != nil || len(offered) != 0 {
		t.Errorf("a granted folder was offered: %+v %v", offered, err)
	}
	// Absence: a host whose logs name no folder is offered nothing.
	h := newFixture(t)
	hs := h.open(t)
	if offered, err := hs.OfferSessionFolders(ctx, t.TempDir()); err != nil || len(offered) != 0 {
		t.Errorf("a home with no sessions was offered: %+v %v", offered, err)
	}
}

// writeSessionLogs writes session logs of the gateway home's shape:
// <home>/logs/dun/<id>.jsonl, each its header line with the cwd.
func writeSessionLogs(t *testing.T, home string, sessions map[string]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, "logs", "dun"), 0o700); err != nil {
		t.Fatal(err)
	}
	for sid, cwd := range sessions {
		if err := os.WriteFile(filepath.Join(home, "logs", "dun", sid+".jsonl"), []byte(`{"dunacpLog":1,"sessionId":"`+sid+`","cwd":"`+cwd+`"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
