// Command ux is bin/ux's helper: the stand-ins a walk needs, and the step
// that turns a recording into the run directory a persona reads.
//
//	ux llm --port-file F [--log L]   an OpenAI-compatible endpoint (stub.go)
//	ux mcp                           a stdio MCP server (stub.go); also run as `notes-mcp`
//	ux assemble …                    write run.json, BRIEF.md, ACTIONS.md (assemble.go)
//	ux sizes -walk F [-size WxH]…    the sizes a walk runs at, "COLS ROWS" per line (sizes.go)
//	ux persona AGENT.md              a persona's brief: its text, the frontmatter off (persona.go)
//	ux forward -listen A -to B       a socket to a port (forward.go): play's way into the container
//	ux playproxy …                   the host's end of it, with the sign-in link (forward.go)
//	ux export … / ux load …          a fixture out of a home, into another (fixture.go)
//	ux check file|proposal|reply …   a trial's check against the home (check.go)
//	ux check open-to-screen|change-to-screen|flaps …  the budgets (budget.go)
//	ux goal task|checks|script|report …  a trial's goal file, and its report (goal.go)
//	ux sim check|relay|run|state|records|judge|report|summary …  owner sims (sim*.go)
package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	// Installed under the name a walk types into dun, it is the MCP server.
	if filepath.Base(os.Args[0]) == "notes-mcp" {
		runMCP(os.Stdin, os.Stdout)
		return
	}
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: ux llm|mcp|assemble|sizes|persona|forward|playproxy|export|load|check|goal|sim [flags]")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "llm":
		runLLM(os.Args[2:])
	case "mcp":
		runMCP(os.Stdin, os.Stdout)
	case "assemble":
		if err := runAssemble(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ux assemble:", err)
			os.Exit(1)
		}
	case "persona":
		if err := runPersona(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ux persona:", err)
			os.Exit(1)
		}
	case "forward":
		if err := runForward(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ux forward:", err)
			os.Exit(1)
		}
	case "playproxy":
		if err := runPlayProxy(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ux playproxy:", err)
			os.Exit(1)
		}
	case "export":
		if err := runExport(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ux export:", err)
			os.Exit(1)
		}
	case "load":
		if err := runLoad(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ux load:", err)
			os.Exit(1)
		}
	case "check":
		home, _ := os.UserHomeDir()
		line, err := runCheck(os.Args[2:], home)
		if err != nil {
			fmt.Println("FAIL", err)
			os.Exit(1)
		}
		fmt.Println("PASS", line)
	case "goal":
		if err := runGoal(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ux goal:", err)
			os.Exit(1)
		}
	case "sim":
		if err := runSim(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ux sim:", err)
			os.Exit(1)
		}
	case "sizes":
		if err := runSizes(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ux sizes:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintln(os.Stderr, "ux: unknown command", os.Args[1])
		os.Exit(2)
	}
}
