package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/oauth"
	"github.com/iodesystems/dun/internal/openurl"
	"github.com/iodesystems/dun/proto"
)

// `dun mcp login|logout <server>`: the person's login to an OAuth server,
// the path /mcp login takes (internal/oauth): through dund's broker when
// dund answers (one token for every session, refreshed there), else this
// process's own client on the shared token file. Only the person logs in:
// a tool call that needs a login fails with exit 3 and names this command.

// mcpLoginTimeout bounds a login: the broker waits five minutes on the
// person.
const mcpLoginTimeout = 6 * time.Minute

func (c *mcpCLI) login(ctx context.Context, verb, id string) error {
	all, err := mcpserver.ResolveProfile(c.cwd, c.cwd, "", nil, nil, nil)
	if err != nil {
		return err
	}
	var s *mcpserver.Server
	for i := range all {
		if all[i].ID == id {
			s = &all[i]
		}
	}
	switch {
	case s == nil:
		return exitWith(2, fmt.Errorf("no server %q in the global or this directory's project layer", id))
	case s.URL == "" || s.OAuth == nil:
		return exitWith(2, fmt.Errorf("%s does not log in with OAuth (no oauth block in its entry)", id))
	}
	spec := *s.OAuth
	spec.ClientSecret = oauth.ClientSecret(spec)
	ctx, cancel := context.WithTimeout(ctx, mcpLoginTimeout)
	defer cancel()
	show := func(id, url string) { fmt.Fprintln(c.stderr, enginecmd.LoginLine(id, url)) }
	res, err := oauthViaDund(ctx, c.home, verb, *s, spec, show)
	if errors.Is(err, errNoDund) {
		oc := oauth.NewClient(s.ID, s.URL, spec, show, openurl.Open)
		if verb == "login" {
			err = oc.Login(ctx, "")
			res.Status = oc.Status()
		} else {
			res.Revoked, err = oc.Logout(ctx)
		}
	}
	if err != nil {
		return fmt.Errorf("%s: %s failed — %w", id, verb, err)
	}
	if verb == "login" {
		fmt.Fprintln(c.stdout, id+": "+res.Status.String())
		return nil
	}
	msg := id + ": logged out (token deleted"
	if res.Revoked {
		msg += " and revoked"
	}
	fmt.Fprintln(c.stdout, msg+")")
	return nil
}

// oauthViaDund runs op (login, logout) in dund's broker; errNoDund when
// dund does not answer. A login's URL comes back to show.
func oauthViaDund(ctx context.Context, home, op string, s mcpserver.Server, spec oauth.Spec, show func(id, url string)) (oauth.Result, error) {
	conn, err := net.DialTimeout("unix", dundcli.Socket(home), 2*time.Second)
	if err != nil {
		return oauth.Result{}, errNoDund
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	cmd := proto.NewCommand(op, &proto.OAuthCmd{OAuthReq: proto.OAuthReq{Op: op, ID: s.ID, URL: s.URL, Spec: oauth.MarshalSpec(spec)}})
	if err := json.NewEncoder(conn).Encode(cmd); err != nil {
		return oauth.Result{}, err
	}
	dec := json.NewDecoder(conn)
	for {
		var ev proto.Event
		if err := dec.Decode(&ev); err != nil {
			return oauth.Result{}, err
		}
		if ev.Re != cmd.CID {
			continue
		}
		switch p := ev.Payload.(type) {
		case *proto.Ack:
			if p.Error != "" {
				return oauth.Result{}, errors.New(p.Error)
			}
		case *proto.McpLogin:
			if p.URL != "" {
				show(p.Server, p.URL)
			}
		case *proto.OAuthResult:
			res := oauth.Result{Authorization: p.Authorization, Revoked: p.Revoked, Status: oauth.UnmarshalStatus(p.Status)}
			if p.Error != "" {
				return res, errors.New(p.Error)
			}
			return res, nil
		}
	}
}
