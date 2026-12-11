package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/relay"
)

// The operator's side of an invite-only relay (docs/relay.md "Invite-only
// relays"): a key pair on the operator's own machine; the relay holds only
// the public half.

const relayUsage = `dun-acp relay: run an invite-only relay (docs/relay.md "Invite-only relays").

  dun-acp relay keygen [--key FILE]
      Make the operator's invite key (FILE, mode 0600; default
      relay-operator.key in dun-acp's home) and print its public key, for
      serve --hostless --invite-key. An existing key is kept and its public
      key printed.
  dun-acp relay invite [--key FILE] [--uses N] [--expires 7d] [--note TEXT]
      Print an invite: it admits N systems (1) until it expires (7d; "never"
      for no end). The note goes only to invites.log beside the key.
  dun-acp relay revoke [--key FILE] (--system ID | --invite ID) [--relay URL]
      Print a signed revocation of a system (its relay id, shown in the
      app's System dialog) or of an invite (its id, in invites.log); with
      --relay, also deliver it to that relay.
`

func relayCmd(dir string, args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, relayUsage)
		os.Exit(2)
	}
	def := filepath.Join(dir, "relay-operator.key")
	switch args[0] {
	case "keygen":
		fs := flag.NewFlagSet("relay keygen", flag.ExitOnError)
		keyFile := fs.String("key", def, "the operator's private key file")
		_ = fs.Parse(args[1:])
		return relayKeygen(*keyFile)
	case "invite":
		fs := flag.NewFlagSet("relay invite", flag.ExitOnError)
		keyFile := fs.String("key", def, "the operator's private key file")
		uses := fs.Int("uses", 1, "how many systems the invite admits")
		expires := fs.String("expires", "7d", `how long it is good for (e.g. 12h, 7d, 30d; "never")`)
		note := fs.String("note", "", "who it is for: written to invites.log beside the key, never into the invite")
		_ = fs.Parse(args[1:])
		return relayInvite(*keyFile, *uses, *expires, *note)
	case "revoke":
		fs := flag.NewFlagSet("relay revoke", flag.ExitOnError)
		keyFile := fs.String("key", def, "the operator's private key file")
		sys := fs.String("system", "", "a system's relay id (32 hex digits)")
		inv := fs.String("invite", "", "an invite's id (16 hex digits, from invites.log)")
		relayURL := fs.String("relay", "", "deliver the revocation to this relay (its address)")
		_ = fs.Parse(args[1:])
		return relayRevoke(*keyFile, *sys, *inv, *relayURL)
	case "-h", "--help", "help":
		fmt.Print(relayUsage)
		return nil
	}
	return fmt.Errorf("relay: no command %q\n\n%s", args[0], relayUsage)
}

const keyHeader = "# dun-acp relay operator key: it signs invites. Keep it secret; the relay needs only its public key.\n"

func loadOperatorKey(file string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%s: no operator key (dun-acp relay keygen makes one)", file)
		}
		return nil, err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		seed, err := base64.StdEncoding.DecodeString(l)
		if err != nil || len(seed) != ed25519.SeedSize {
			break
		}
		return ed25519.NewKeyFromSeed(seed), nil
	}
	return nil, fmt.Errorf("%s: not an operator key file", file)
}

func pubLine(k ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(k.Public().(ed25519.PublicKey))
}

func relayKeygen(file string) error {
	if k, err := loadOperatorKey(file); err == nil {
		fmt.Fprintf(os.Stderr, "dun-acp: %s exists; keeping it. Its public key:\n", file)
		fmt.Println(pubLine(k))
		return nil
	} else if _, statErr := os.Stat(file); statErr == nil {
		return err
	}
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "%s%s\n", keyHeader, base64.StdEncoding.EncodeToString(k.Seed()))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "dun-acp: wrote %s (mode 0600). Its public key, for serve --hostless --invite-key:\n", file)
	fmt.Println(pubLine(k))
	return nil
}

// parseExpiry reads 7d, 12h, 90m or "never".
func parseExpiry(s string) (time.Duration, error) {
	if s == "never" || s == "0" {
		return 0, nil
	}
	if d, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(d)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("--expires %q: e.g. 7d, 12h or never", s)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("--expires %q: e.g. 7d, 12h or never", s)
	}
	return d, nil
}

func relayInvite(file string, uses int, expires, note string) error {
	k, err := loadOperatorKey(file)
	if err != nil {
		return err
	}
	d, err := parseExpiry(expires)
	if err != nil {
		return err
	}
	var exp time.Time
	if d > 0 {
		exp = time.Now().Add(d)
	}
	code, inv, err := relay.MintInvite(k, exp, uses)
	if err != nil {
		return err
	}
	until := "never expires"
	if !exp.IsZero() {
		until = "expires " + exp.Format(time.RFC3339)
	}
	logLine := fmt.Sprintf("%s invite %s uses %d %s note %q\n", time.Now().Format(time.RFC3339), inv.ID, uses, until, note)
	lf, err := os.OpenFile(filepath.Join(filepath.Dir(file), "invites.log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err == nil {
		_, _ = lf.WriteString(logLine)
		_ = lf.Close()
	}
	fmt.Fprintf(os.Stderr, "dun-acp: invite %s: admits %d system(s); %s\n", inv.ID, uses, until)
	fmt.Println(code)
	return nil
}

func relayRevoke(file, sys, inv, relayURL string) error {
	if (sys == "") == (inv == "") {
		return errors.New("relay revoke: --system ID or --invite ID")
	}
	k, err := loadOperatorKey(file)
	if err != nil {
		return err
	}
	kind, id := byte(relay.RevokeSystem), sys
	if inv != "" {
		kind, id = relay.RevokeInvite, inv
	}
	code, err := relay.MintRevocation(k, kind, strings.ToLower(id))
	if err != nil {
		return err
	}
	fmt.Println(code)
	if relayURL == "" {
		fmt.Fprintf(os.Stderr, "dun-acp: deliver it with: dun-acp relay revoke ... --relay URL (or POST {\"revocation\": ...} to URL/relay/revoke)\n")
		return nil
	}
	body, _ := json.Marshal(map[string]string{"revocation": code})
	resp, err := http.Post(strings.TrimRight(relayURL, "/")+"/relay/revoke", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the relay refused it: %s %s", resp.Status, strings.TrimSpace(string(b)))
	}
	fmt.Fprintln(os.Stderr, "dun-acp: the relay applied it")
	return nil
}
