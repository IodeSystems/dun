package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/pairing"
	"github.com/skip2/go-qrcode"
)

// errNoTerminal is `dun-acp pair` with no code and no terminal to ask in.
var errNoTerminal = errors.New("dun-acp pair with no code asks you to confirm the join: run it in a terminal, or run dun-acp pair CODE --relay URL with the code the device already in shows")

// pairShow is `dun-acp pair --relay URL` with no code (docs/relay.md
// "Either side shows the code", increment c): it prints a QR of the
// slot's link and the link, a new pair when the slot dies unopened; on
// the member's frame it asks "Join <system> at <origin>? [y/N]" on in;
// then it joins and prints the number to type on the other device. ansi
// false prints the link only, no QR.
func pairShow(ctx context.Context, out io.Writer, in io.Reader, ansi bool, relayURL, name string, h *acpsys.Host) (string, error) {
	shown := 0
	answers := bufio.NewReader(in)
	sys, err := pairing.ReverseHost(ctx, relayURL, name, h, pairing.ReverseUI{
		Show: func(link string) {
			if shown > 0 {
				fmt.Fprintln(out, "This code expired. A new one:")
			} else {
				what := "scan this"
				if !ansi {
					what = "open this link there"
				}
				fmt.Fprintf(out, "Adding %s to a system on %s.\nOn the device already in, open Add a host, choose Scan its code, and %s:\n", name, relayURL, what)
			}
			shown++
			if ansi {
				fmt.Fprint(out, "\n"+terminalQR(link))
			}
			fmt.Fprintf(out, "\n%s\n\n", link)
		},
		Confirm: func(system, origin string) (bool, error) {
			fmt.Fprintf(out, "Join %s at %s? [y/N] ", system, origin)
			line, err := answers.ReadString('\n')
			if err != nil && line == "" {
				fmt.Fprintln(out)
				return false, nil
			}
			a := strings.ToLower(strings.TrimSpace(line))
			return a == "y" || a == "yes", nil
		},
		Numbered: printNumber(out),
	})
	if errors.Is(err, pairing.ErrNotJoined) {
		return "", errors.New("not joined: nothing changed. The other device's code expires unused")
	}
	return sys, err
}

// qrQuiet is the white margin around the QR, in modules.
const qrQuiet = 2

// terminalQR draws text as a QR in half blocks with explicit ANSI colors:
// black modules on white, a 2-module white quiet zone, so it reads the same
// on a light or a dark terminal. Each line is two module rows: "▀" in the
// top row's color over the bottom row's as its background.
func terminalQR(text string) string {
	q, err := qrcode.New(text, qrcode.Medium)
	if err != nil {
		return "(the QR could not be drawn: " + err.Error() + ")\n"
	}
	q.DisableBorder = true
	bits := q.Bitmap()
	n := len(bits) + 2*qrQuiet
	dark := func(y, x int) bool {
		y, x = y-qrQuiet, x-qrQuiet
		return y >= 0 && x >= 0 && y < len(bits) && x < len(bits) && bits[y][x]
	}
	var b strings.Builder
	for y := 0; y < n; y += 2 {
		for x := 0; x < n; x++ {
			fg, bg := "97", "107" // white over white
			if dark(y, x) {
				fg = "30"
			}
			if y+1 < n && dark(y+1, x) {
				bg = "40"
			}
			b.WriteString("\x1b[" + fg + ";" + bg + "m▀")
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String()
}

// printNumber prints the join number, both ways the host joins.
func printNumber(out io.Writer) func(string) {
	return func(n string) { fmt.Fprintf(out, "Type this number on the other device: %s\n", n) }
}
