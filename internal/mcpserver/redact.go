package mcpserver

import (
	"context"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Redact is msg with s's secrets taken out, for a message a client or a
// model reads (a start error, a call error; docs/mcpx-protocol.md: a reply
// never carries a header, an env value, an argument's secret, a URL's
// query or a token): header values, env values, the bearer, the token
// command, the OAuth client secret, the secret values in s's arguments
// (ArgSecrets), and any URL's query.
func Redact(s Server, msg string) string {
	var secrets []string
	// Each value as written and as sent ($NAME read from the environment).
	for _, v := range s.Headers {
		x := os.ExpandEnv(v)
		secrets = append(secrets, v, strings.TrimPrefix(v, "Bearer "), x, strings.TrimPrefix(x, "Bearer "))
	}
	for _, kv := range s.Env {
		if _, v, ok := strings.Cut(kv, "="); ok {
			secrets = append(secrets, v, os.ExpandEnv(v))
		}
	}
	secrets = append(secrets, s.Bearer, os.ExpandEnv(s.Bearer), s.TokenCmd)
	secrets = append(secrets, liveSecrets(s.ID)...)
	if s.OAuth != nil {
		secrets = append(secrets, s.OAuth.ClientSecret)
	}
	secrets = append(secrets, ArgSecrets(s.Args)...)
	// Longest first, so a value inside another is not left half shown.
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	for _, v := range secrets {
		if len(v) >= 4 {
			msg = strings.ReplaceAll(msg, v, "[redacted]")
		}
	}
	return urlQuery.ReplaceAllString(msg, "$1?[redacted]")
}

// The secrets a server got at run time (a token command's output, an
// OAuth access token), by server id, the last few of each: Redact takes
// them out too.
var (
	liveMu  sync.Mutex
	liveTok = map[string][]string{}
)

const liveKeep = 8

// AddSecret records v as a secret of server id for Redact ("Bearer " is
// dropped; short values are ignored).
func AddSecret(id, v string) {
	v = strings.TrimSpace(strings.TrimPrefix(v, "Bearer "))
	if id == "" || len(v) < 4 {
		return
	}
	liveMu.Lock()
	defer liveMu.Unlock()
	l := liveTok[id]
	for _, x := range l {
		if x == v {
			return
		}
	}
	l = append(l, v)
	if len(l) > liveKeep {
		l = l[len(l)-liveKeep:]
	}
	liveTok[id] = l
}

// RecordAuth wraps an Authorization hook (a token command's, OAuth's) so
// each token it returns is a secret of server id for Redact (nil: nil).
func RecordAuth(id string, f func(context.Context) (string, error)) func(context.Context) (string, error) {
	if f == nil {
		return nil
	}
	return func(ctx context.Context) (string, error) {
		v, err := f(ctx)
		if err == nil {
			AddSecret(id, v)
		}
		return v, err
	}
}

func liveSecrets(id string) []string {
	liveMu.Lock()
	defer liveMu.Unlock()
	return append([]string(nil), liveTok[id]...)
}

var urlQuery = regexp.MustCompile(`(https?://[^\s?#"']+)[?#][^\s"']*`)

var (
	// secretName is a flag or variable name that names a secret.
	secretName = regexp.MustCompile(`(?i)(token|secret|passw(or)?d|pwd|api[-_]?key|apikey|access[-_]?key|private[-_]?key|auth|bearer|credential|cookie|session[-_]?key|dsn)`)
	// envArg is an argument in env form (`-e NAME=value`, `env NAME=value`).
	envArg = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=(.+)$`)
	// headerArg is an argument in header form ("Name: value").
	headerArg = regexp.MustCompile(`^[A-Za-z0-9-]+:\s*(.+)$`)
	// bearerIn is a bearer token anywhere in an argument.
	bearerIn = regexp.MustCompile(`(?i)\bbearer\s+(\S+)`)
	// tokenShaped is a value in a known token form.
	tokenShaped = regexp.MustCompile(`^(gh[pousr]_|github_pat_|glpat-|sk-|xox[abprs]-|AKIA|ya29\.|eyJ)[A-Za-z0-9._\-]{8,}$`)
)

// ArgSecrets is the values in args that are, or may be, secrets, by the
// rules Redact applies to the other fields: an env-form argument's value
// (NAME=value, as an env entry), a header-form argument's value after -H
// or --header (as a header), a bearer token, the value of a flag whose
// name names a secret (--token x, --api-key=x), and a value in a known
// token form (ghp_…, sk-…, a JWT). A URL's query is redacted by Redact
// wherever it is.
func ArgSecrets(args []string) []string {
	var out []string
	for i, a := range args {
		prev := ""
		if i > 0 {
			prev = args[i-1]
		}
		if m := bearerIn.FindStringSubmatch(a); m != nil {
			out = append(out, m[1])
		}
		if tokenShaped.MatchString(a) {
			out = append(out, a)
		}
		if m := envArg.FindStringSubmatch(a); m != nil {
			out = append(out, m[1])
			continue
		}
		if prev == "-H" || prev == "--header" || prev == "--headers" {
			if m := headerArg.FindStringSubmatch(a); m != nil {
				out = append(out, m[1])
			}
			continue
		}
		if strings.HasPrefix(a, "-") {
			if name, v, ok := strings.Cut(a, "="); ok && secretName.MatchString(name) {
				out = append(out, v)
			}
			continue
		}
		if strings.HasPrefix(prev, "-") && !strings.Contains(prev, "=") && secretName.MatchString(prev) {
			out = append(out, a)
		}
	}
	return out
}

// RedactError is err with Redact's message; errors.Is and errors.As still
// see err.
func RedactError(s Server, err error) error {
	if err == nil {
		return nil
	}
	return redacted{msg: Redact(s, err.Error()), err: err}
}

type redacted struct {
	msg string
	err error
}

func (r redacted) Error() string { return r.msg }
func (r redacted) Unwrap() error { return r.err }
