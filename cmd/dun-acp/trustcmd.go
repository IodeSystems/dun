package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/user"

	"github.com/iodesystems/agentkit/trust/keypart"
	"github.com/iodesystems/dun/internal/acpgw"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/hosttrust"
	"github.com/iodesystems/dun/internal/trustkp"
)

// dun-acp trust: the separate user's half of trust's setup (docs/dun-acp.md
// "Trust: the one elevation"). trust-setup.sh runs these as the user:
//
//	dun-acp trust scripts DIR       the shipped scripts, for the one elevation
//	dun-acp trust link --host H --queue Q --person P [--unit U]
//	                                records the setup in this gateway's home
//	                                and prints exec-link.json for root
//	dun-acp trust host-key INIT     trust exec's link key: trust exec --init
//	                                --json's line (or the key in hex)
//	dun-acp trust status            what is set up, granted and run
const trustUsage = "usage: dun-acp trust scripts DIR | link --host H --queue Q --person P [--unit U] | host-key INIT-JSON|HEX | status"

func trustCmd(dir string, args []string) error {
	if len(args) == 0 {
		return errors.New(trustUsage)
	}
	switch args[0] {
	case "scripts":
		if len(args) != 2 {
			return errors.New(trustUsage)
		}
		return hosttrust.WriteScripts(args[1])
	case "link":
		fs := flag.NewFlagSet("trust link", flag.ExitOnError)
		host := fs.String("host", "", "this host's name in the grants (trust exec's names)")
		queue := fs.String("queue", "", "the drain's queue folder")
		person := fs.String("person", "", "the account that installed it (owns the folders granted)")
		unit := fs.String("unit", "dun-acp", "the gateway's service")
		_ = fs.Parse(args[1:])
		if *host == "" || *queue == "" || *person == "" {
			return errors.New(trustUsage)
		}
		me, err := user.Current()
		if err != nil {
			return err
		}
		p, err := user.Lookup(*person)
		if err != nil {
			return err
		}
		h, err := acpsys.OpenHost(dir)
		if err != nil {
			return err
		}
		home, _ := os.UserHomeDir()
		b, err := hosttrust.Link(hosttrust.Setup{Host: *host, User: me.Username, Person: *person, PersonHome: p.HomeDir, Home: home,
			Gateway: dir, Unit: *unit, Queue: *queue}, h.LogState())
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(b)
		return err
	case "host-key":
		if len(args) != 2 {
			return errors.New(trustUsage)
		}
		return hosttrust.SetHostKey(dir, args[1])
	case "status":
		st, err := hosttrust.ReadSetup(dir)
		if err != nil {
			return err
		}
		if st == nil {
			fmt.Println("not set up: this host runs as its person's own user (install.sh --user dun sets up a separate one)")
			return nil
		}
		out := map[string]any{"setup": st, "machine": hosttrust.ReadMachine("", st.Unit)}
		// The runs read beside the gateway (no lock): it may be running.
		runs, err := hosttrust.ReadRuns(context.Background(), dir)
		if err != nil {
			return err
		}
		out["runs"] = runs
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	return errors.New(trustUsage)
}

// enableKeypart opens the home's split-key ceremonies (internal/trustkp),
// served to the devices through the host's link at /_sys/keypart/, their
// events pushed to the desks; nil when its store cannot be opened.
func enableKeypart(ctx context.Context, dir string, s *acpgw.Server, h *acpsys.Host) *trustkp.Service {
	kp, err := trustkp.Open(dir, h)
	if err != nil {
		log.Printf("dun-acp: the split key's ceremonies are off: %v", err)
		return nil
	}
	context.AfterFunc(ctx, func() { _ = kp.Close() })
	kp.Push = func(e keypart.Event) { s.PushTrust(e) }
	return kp
}

// enableTrust embeds the trust Authority in the gateway when this home is
// set up for it: the run approvals are checked against h's log, and trust
// exec's claims are served on the home's socket until ctx ends. With kp,
// the system's split key is among the Authority's keys (and reloaded when
// the log's setting changes), and kp records approvals in it.
func enableTrust(ctx context.Context, dir string, s *acpgw.Server, h *acpsys.Host, kp *trustkp.Service) error {
	var o hosttrust.Options
	if kp != nil {
		o = hosttrust.Options{Keys: kp.Keys, Split: kp.Split}
	}
	svc, err := hosttrust.OpenWith(dir, o)
	if err != nil || svc == nil {
		return err
	}
	context.AfterFunc(ctx, func() { _ = svc.Close() })
	if kp != nil {
		kp.Keypart().Attach(svc.Authority())
		kp.Watch(ctx)
	}
	subject := hosttrust.Subject(h.Keys.SignPub())
	svc.Approved = func(id, sha string, device []byte) bool {
		return hosttrust.ApprovedIn(h.LogCopy(), subject, id, sha, device)
	}
	s.EnableTrust(svc, subject)
	go func() {
		if err := svc.Serve(ctx); err != nil && ctx.Err() == nil {
			log.Printf("dun-acp: trust's link: %v", err)
		}
	}()
	// The move's offer (docs/dun-acp.md "Moving a paired host in place"):
	// each folder the moved home's sessions used is offered as a pending
	// folder-grant run, for the person to approve in the window — offered,
	// not automatic. A fresh install's home holds no session logs, so it
	// offers nothing; a restart offers each folder once, the run beside it
	// covering it after.
	go func() {
		offered, err := svc.OfferSessionFolders(ctx, s.TrustRoot)
		switch {
		case err != nil:
			log.Printf("dun-acp: offering the sessions' folders: %v", err)
		case len(offered) > 0:
			log.Printf("dun-acp: offered %d folder grant run(s) for the sessions' folders: pending the person's approval", len(offered))
		}
	}()
	return nil
}
