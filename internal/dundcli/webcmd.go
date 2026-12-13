package dundcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/spf13/cobra"

	"github.com/iodesystems/dun/proto"
)

// `dund enable|disable web` (web.go).

func enableCmd(l *loader) *cobra.Command {
	c := &cobra.Command{Use: "enable", Short: "turn on the HTTP listener peer dunds connect to (web)"}
	var addr string
	web := &cobra.Command{
		Use:   "web",
		Short: "serve /peer, where other dunds connect (docs/multi-host.md)",
		Long: "Starts dund's HTTP listener now, and at every later start (saved in\n" +
			"<home>/dund/web.json). It serves /peer, the WebSocket other dunds dial\n" +
			"(dun dund connect), and /healthz. Default address " + defaultWebAddr + ".",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return webSet(l, cmd.OutOrStdout(), proto.WebSet{Enable: ptr(true), Addr: addr})
		},
	}
	web.Flags().StringVar(&addr, "addr", "", "host:port to listen on (default: the saved one, else "+defaultWebAddr+")")
	c.AddCommand(web)
	return c
}

func disableCmd(l *loader) *cobra.Command {
	c := &cobra.Command{Use: "disable", Short: "turn off the HTTP listener (web)"}
	c.AddCommand(&cobra.Command{
		Use: "web", Short: "stop the HTTP listener, now and at later starts", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return webSet(l, cmd.OutOrStdout(), proto.WebSet{Enable: ptr(false)})
		},
	})
	return c
}

func ptr[T any](v T) *T { return &v }

// webSet sends ws to the running dund, or, when none answers, saves it for
// the next start.
func webSet(l *loader, out io.Writer, ws proto.WebSet) error {
	l.load()
	st, err := webSetLive(l.socket(), ws)
	if errors.Is(err, errNoDund) {
		return webSetOffline(l, out, ws)
	}
	if err != nil {
		return err
	}
	printWeb(out, st)
	return nil
}

var errNoDund = errors.New("no dund")

func webSetLive(sock string, ws proto.WebSet) (proto.WebState, error) {
	c, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return proto.WebState{}, errNoDund
	}
	defer c.Close()
	if err := json.NewEncoder(c).Encode(proto.NewCommand("web", &ws)); err != nil {
		return proto.WebState{}, err
	}
	_ = c.SetReadDeadline(time.Now().Add(15 * time.Second))
	dec := json.NewDecoder(c)
	for {
		var ev proto.Event
		if err := dec.Decode(&ev); err != nil {
			return proto.WebState{}, err
		}
		if ev.Re != "web" {
			continue
		}
		switch p := ev.Payload.(type) {
		case *proto.Ack:
			if p.Error != "" {
				return proto.WebState{}, errors.New(p.Error)
			}
		case *proto.WebState:
			return *p, nil
		}
	}
}

func webSetOffline(l *loader, out io.Writer, ws proto.WebSet) error {
	st, ok, err := loadWebState(l.home)
	if err != nil {
		return err
	}
	if !ok {
		// What the next start would seed from: the installed unit's flag.
		if a := unitWebAddr(l.home); a != "" {
			st = webState{Enabled: true, Addr: a}
		}
	}
	st, err = applyWebSet(st, ws)
	if err != nil {
		return err
	}
	if err := saveWebState(l.home, st); err != nil {
		return err
	}
	printWeb(out, wireState(st, false))
	fmt.Fprintf(out, "dund is not running: saved in %s; applies when dund next starts\n", webStatePath(l.home))
	return nil
}

func printWeb(out io.Writer, st proto.WebState) {
	switch {
	case !st.Enabled:
		fmt.Fprintf(out, "web: off (address %s)\n", st.Addr)
	case st.Listening:
		fmt.Fprintf(out, "web: on at %s (peers connect at ws://%s%s)\n", st.Addr, st.Addr, peerPath)
	default:
		fmt.Fprintf(out, "web: on at %s\n", st.Addr)
	}
}
