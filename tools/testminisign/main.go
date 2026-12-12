// Command testminisign stands in for the minisign CLI in tests.
//
// site/install.sh refuses to install without the minisign CLI to verify the
// release manifest's signature, and minisign is not a guaranteed dependency
// on a user machine — nor is it present in the test sandbox. install.sh's
// caller in this repo's tests puts this program on PATH as `minisign` in its
// place. It speaks the one dialect install.sh uses:
//
//	minisign -V -m MSG -x SIG -p KEY
//
// and verifies SIG against MSG with the same verifier the app uses at
// install time — internal/update, whose own tests check it byte-for-byte
// against real `minisign` CLI output. Exit 0 verifies, 1 does not, 2 usage.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/iodesystems/dun/internal/update"
)

func main() {
	verbose := flag.Bool("V", false, "verify signature")
	msgPath := flag.String("m", "", "file the signature was made over")
	sigPath := flag.String("x", "", "signature file (.minisig)")
	keyPath := flag.String("p", "", "public key file")
	flag.Parse()
	if !*verbose || *msgPath == "" || *sigPath == "" || *keyPath == "" {
		fmt.Fprintln(os.Stderr, "testminisign: only -V -m MSG -x SIG -p KEY is supported")
		os.Exit(2)
	}
	kb, err := os.ReadFile(*keyPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "testminisign: reading key:", err)
		os.Exit(1)
	}
	keys, err := update.ParseKeys(string(kb))
	if err != nil {
		fmt.Fprintln(os.Stderr, "testminisign: parsing key:", err)
		os.Exit(1)
	}
	sb, err := os.ReadFile(*sigPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "testminisign: reading signature:", err)
		os.Exit(1)
	}
	mb, err := os.ReadFile(*msgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "testminisign: reading message:", err)
		os.Exit(1)
	}
	if _, err := update.VerifyAny(mb, string(sb), keys); err != nil {
		fmt.Fprintln(os.Stderr, "testminisign: signature BAD:", err)
		os.Exit(1)
	}
	fmt.Println("Signature and crypto good")
}
