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
	"text/tabwriter"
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
                       [--user ID] [--email ADDR] [--name NAME]
      Print an invite: it admits N systems (1) until it expires (7d; "never"
      for no end). With --user (or --email alone: a new id, u_...), the
      invite names the user the systems it admits belong to, signed into
      it; without, whoever redeems it gives their email and name. The note,
      and the user, go to invites.log beside the key.
  dun-acp relay revoke [--key FILE] (--system ID | --invite ID | --user ID) [--relay URL]
      Print a signed revocation of a system (its relay id, shown in the
      app's System dialog), an invite (its id, in invites.log) or a user
      (every system bound to it, and any invite naming it); with --relay,
      also deliver it to that relay.
  dun-acp relay user set --system ID (--user ID | --email ADDR) [--email ADDR] [--name NAME] --relay URL [--key FILE]
      Bind an admitted system to a user (a signed statement, delivered to
      the relay): the operator's word, so its email counts as verified.
  dun-acp relay user show --system ID --relay URL [--key FILE] [--json]
      Show an admitted system and its user.
  dun-acp relay systems --relay URL [--key FILE] [--user ID] [--json]
      List the relay's admitted systems with their users (a signed request).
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
		user := fs.String("user", "", "the user the systems it admits belong to: an id (letters, digits, . _ -); with only --email, a new one")
		email := fs.String("email", "", "the user's email (signed into the invite)")
		name := fs.String("name", "", "the user's display name (signed into the invite)")
		_ = fs.Parse(args[1:])
		u, err := userFlags(*user, *email, *name)
		if err != nil {
			return err
		}
		return relayInvite(*keyFile, *uses, *expires, *note, u)
	case "revoke":
		fs := flag.NewFlagSet("relay revoke", flag.ExitOnError)
		keyFile := fs.String("key", def, "the operator's private key file")
		sys := fs.String("system", "", "a system's relay id (32 hex digits)")
		inv := fs.String("invite", "", "an invite's id (16 hex digits, from invites.log)")
		user := fs.String("user", "", "a user's id: every system bound to it")
		relayURL := fs.String("relay", "", "deliver the revocation to this relay (its address)")
		_ = fs.Parse(args[1:])
		return relayRevoke(*keyFile, *sys, *inv, *user, *relayURL)
	case "user":
		if len(args) < 2 || (args[1] != "set" && args[1] != "show") {
			return fmt.Errorf("relay user: set or show\n\n%s", relayUsage)
		}
		fs := flag.NewFlagSet("relay user "+args[1], flag.ExitOnError)
		keyFile := fs.String("key", def, "the operator's private key file")
		sys := fs.String("system", "", "the system's relay id (32 hex digits, in its System dialog)")
		relayURL := fs.String("relay", "", "the relay (its address)")
		user := fs.String("user", "", "the user's id; with only --email, a new one")
		email := fs.String("email", "", "the user's email")
		name := fs.String("name", "", "the user's display name")
		asJSON := fs.Bool("json", false, "print JSON")
		_ = fs.Parse(args[2:])
		if *sys == "" || *relayURL == "" {
			return errors.New("relay user " + args[1] + ": --system ID and --relay URL")
		}
		if args[1] == "show" {
			return relaySystems(*keyFile, *relayURL, strings.ToLower(*sys), "", *asJSON)
		}
		u, err := userFlags(*user, *email, *name)
		if err != nil {
			return err
		}
		if u == nil {
			return errors.New("relay user set: --user ID or --email ADDR")
		}
		return relayUserSet(*keyFile, *relayURL, strings.ToLower(*sys), *u)
	case "systems":
		fs := flag.NewFlagSet("relay systems", flag.ExitOnError)
		keyFile := fs.String("key", def, "the operator's private key file")
		relayURL := fs.String("relay", "", "the relay (its address)")
		user := fs.String("user", "", "only this user's systems")
		asJSON := fs.Bool("json", false, "print JSON")
		_ = fs.Parse(args[1:])
		if *relayURL == "" {
			return errors.New("relay systems: --relay URL")
		}
		return relaySystems(*keyFile, *relayURL, "", *user, *asJSON)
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

// userFlags is --user/--email/--name: nil with none; a new id when only
// --email or --name is given.
func userFlags(id, email, name string) (*relay.User, error) {
	if id == "" && email == "" && name == "" {
		return nil, nil
	}
	if id == "" {
		if email == "" {
			return nil, errors.New("--name needs --user or --email")
		}
		id = relay.NewUserID()
	}
	u := relay.User{ID: id, Email: strings.TrimSpace(email), Name: strings.TrimSpace(name)}
	if err := u.Check(); err != nil {
		return nil, err
	}
	return &u, nil
}

func relayInvite(file string, uses int, expires, note string, user *relay.User) error {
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
	var users []relay.User
	if user != nil {
		users = append(users, *user)
	}
	code, inv, err := relay.MintInvite(k, exp, uses, users...)
	if err != nil {
		return err
	}
	until := "never expires"
	if !exp.IsZero() {
		until = "expires " + exp.Format(time.RFC3339)
	}
	logLine := fmt.Sprintf("%s invite %s uses %d %s note %q", time.Now().Format(time.RFC3339), inv.ID, uses, until, note)
	if user != nil {
		logLine += fmt.Sprintf(" user %q email %q name %q", user.ID, user.Email, user.Name)
	}
	logLine += "\n"
	lf, err := os.OpenFile(filepath.Join(filepath.Dir(file), "invites.log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err == nil {
		_, _ = lf.WriteString(logLine)
		_ = lf.Close()
	}
	fmt.Fprintf(os.Stderr, "dun-acp: invite %s: admits %d system(s); %s\n", inv.ID, uses, until)
	if user != nil {
		fmt.Fprintf(os.Stderr, "dun-acp: for user %s\n", user.ID)
	}
	fmt.Println(code)
	return nil
}

func relayRevoke(file, sys, inv, user, relayURL string) error {
	n := 0
	for _, v := range []string{sys, inv, user} {
		if v != "" {
			n++
		}
	}
	if n != 1 {
		return errors.New("relay revoke: --system ID, --invite ID or --user ID")
	}
	k, err := loadOperatorKey(file)
	if err != nil {
		return err
	}
	kind, id := byte(relay.RevokeSystem), strings.ToLower(sys)
	switch {
	case inv != "":
		kind, id = relay.RevokeInvite, strings.ToLower(inv)
	case user != "":
		kind, id = relay.RevokeUser, user
	}
	code, err := relay.MintRevocation(k, kind, id)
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

// postRelay posts v to the relay's path; the answer, or the relay's
// refusal as an error.
func postRelay(relayURL, path string, v, out any) error {
	body, _ := json.Marshal(v)
	resp, err := http.Post(strings.TrimRight(relayURL, "/")+path, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error, Reason string }
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return fmt.Errorf("the relay refused it: %s (%s)", e.Error, e.Reason)
		}
		return fmt.Errorf("the relay refused it: %s %s", resp.Status, strings.TrimSpace(string(b)))
	}
	return json.Unmarshal(b, out)
}

func relayUserSet(file, relayURL, sys string, u relay.User) error {
	k, err := loadOperatorKey(file)
	if err != nil {
		return err
	}
	var out struct{ User relay.User }
	if err := postRelay(relayURL, "/relay/user", relay.SignOperator(k, relay.OpUserSet, sys, &u), &out); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "dun-acp: system %s now belongs to user %s\n", sys, out.User.ID)
	return nil
}

func relaySystems(file, relayURL, sys, user string, asJSON bool) error {
	k, err := loadOperatorKey(file)
	if err != nil {
		return err
	}
	var out struct{ Systems []relay.SystemInfo }
	if err := postRelay(relayURL, "/relay/systems", relay.SignOperator(k, relay.OpSystems, sys, nil), &out); err != nil {
		return err
	}
	list := out.Systems[:0]
	for _, s := range out.Systems {
		if user == "" || (s.User != nil && s.User.ID == user) {
			list = append(list, s)
		}
	}
	if sys != "" && len(list) == 0 {
		return fmt.Errorf("no system %s is admitted on %s", sys, relayURL)
	}
	if asJSON {
		e := json.NewEncoder(os.Stdout)
		e.SetIndent("", "  ")
		return e.Encode(list)
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SYSTEM\tADMITTED\tMEMBERS\tSTATE\tUSER\tEMAIL\tNAME")
	for _, s := range list {
		state := "admitted"
		if s.Revoked {
			state = "revoked"
		}
		id, email, name := "-", "-", "-"
		if s.User != nil {
			id, email, name = s.User.ID, s.User.Email, s.User.Name
			if email == "" {
				email = "-"
			} else if !s.User.EmailVerified {
				email += " (unverified)"
			}
			if name == "" {
				name = "-"
			}
		}
		if s.Pending != nil {
			email += " (confirming " + s.Pending.Email + ")"
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\t%s\t%s\n", s.Sys, time.UnixMilli(s.At).Format("2006-01-02 15:04"), s.Members, state, id, email, name)
	}
	return tw.Flush()
}
