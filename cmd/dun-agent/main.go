// Command dun-agent is the host side of dun's multi-host: run it on the
// machine that will serve MCP servers from, and it pairs with the engine's
// dund — that machine joins the engine as a paired host (docs/multi-host.md).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/iodesystems/dun/internal/dunagent"
	"github.com/iodesystems/dun/internal/dunconfig"
)

var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "dun-agent:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("dun-agent", flag.ContinueOnError)
	dundAddr := fs.String("dund", "", "the engine's dund web listener: host:port (run `dun dund enable web` there)")
	name := fs.String("name", "", "this host's name as a paired host (default: the host's name)")
	home := fs.String("home", dunconfig.DunHome(), "dun's home; the agent's identity lives in <home>/dun-agent")
	showVersion := fs.Bool("version", false, "print the version and exit")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "usage: dun-agent --dund host:port [--name <name>] [--home <dir>]\n\nPairs this machine with a running dund as a paired host, and keeps the link up.\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if *showVersion {
		fmt.Println("dun-agent " + version)
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("dun-agent takes no arguments (got %q)", fs.Args())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir := *home
	if dir == "" {
		dir = dunconfig.DunHome()
	}
	return dunagent.Run(ctx, dunagent.Config{
		Dir:      dir + "/dun-agent",
		Name:     *name,
		DundAddr: *dundAddr,
		Build:    "dun-agent/" + version,
		Out:      os.Stdout,
	})
}
