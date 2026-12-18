package acpgw

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/iodesystems/dun/internal/oidclogin"
)

// CallbackFor is the callback a browser on this host uses for a gateway
// listening on addr: /auth/callback on it, with an unspecified host
// (":7477", "0.0.0.0:7477") read as localhost.
func CallbackFor(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr + oidclogin.CallbackPath
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port) + oidclogin.CallbackPath
}

// CheckOIDC is the sign-in half of `dun-acp serve --check` (aw4
// i_1m7s57qff59xrjd18j0p6r): a bad client id or an unlisted callback used to
// show only when someone came back from the provider. It checks offline what
// the flags alone can say — the issuer is an https URL (http on loopback), the
// client id is there, the callback is an absolute URL ending in /auth/callback
// that agrees with addr — and, when online, fetches the issuer's discovery
// document (bounded by oidclogin.DiscoverTimeout) and checks it serves the
// code flow with PKCE for a public client, then asks the authorize endpoint
// whether it takes the client and the callback (oidclogin.RP.Preflight).
//
// notes are what was checked and what could not be; err lists every problem.
// A configuration with no sign-in has nothing to check.
func CheckOIDC(ctx context.Context, c OIDCConfig, addr string, online bool) (notes []string, err error) {
	if !c.On() {
		return []string{"sign-in: off (no --oidc-*)"}, nil
	}
	if err := c.Check(); err != nil {
		return nil, err
	}
	var bad []string
	problem := func(f string, a ...any) { bad = append(bad, fmt.Sprintf(f, a...)) }
	note := func(f string, a ...any) { notes = append(notes, fmt.Sprintf(f, a...)) }

	// The issuer.
	if iu, err := url.Parse(c.Issuer); err != nil || iu.Host == "" || (iu.Scheme != "https" && iu.Scheme != "http") {
		problem("--oidc-issuer %q is not an absolute http(s) URL", c.Issuer)
	} else {
		switch {
		case iu.Scheme == "http" && !loopbackHost(iu.Hostname()):
			problem("--oidc-issuer %s: an issuer is https (http only on loopback)", c.Issuer)
		case iu.RawQuery != "" || iu.Fragment != "" || iu.User != nil:
			problem("--oidc-issuer %s: an issuer has no query, fragment or user", c.Issuer)
		default:
			note("issuer: %s", c.Issuer)
		}
	}
	// The client id.
	if strings.TrimSpace(c.ClientID) != c.ClientID || strings.ContainsAny(c.ClientID, " \t\r\n") {
		problem("--oidc-client-id %q has spaces in it", c.ClientID)
	} else {
		note("client id: %s (a public app with PKCE, no secret)", c.ClientID)
	}
	// The callback, and that it agrees with where the gateway listens.
	cb := c.Redirect
	if cb == "" {
		cb = CallbackFor(addr)
	}
	_, lport, lerr := net.SplitHostPort(addr)
	lhost, _, _ := net.SplitHostPort(addr)
	if cu, err := url.Parse(cb); err != nil || cu.Host == "" || (cu.Scheme != "https" && cu.Scheme != "http") {
		problem("--oidc-redirect %q is not an absolute http(s) URL", cb)
	} else {
		ok := true
		if !strings.HasSuffix(cu.Path, oidclogin.CallbackPath) {
			problem("callback %s: the gateway takes the provider's answer at %s; the callback's path must end in it", cb, oidclogin.CallbackPath)
			ok = false
		}
		if cu.Fragment != "" {
			problem("callback %s: a redirect URI has no fragment", cb)
			ok = false
		}
		if loopbackHost(cu.Hostname()) {
			port := cu.Port()
			if port == "" {
				port = map[string]string{"http": "80", "https": "443"}[cu.Scheme]
			}
			if lerr == nil && lport != "0" && port != lport {
				problem("callback %s is on port %s of this machine, but the gateway listens on %s", cb, port, addr)
				ok = false
			}
		} else {
			if cu.Scheme == "http" {
				note("callback %s is plain http on another host: most providers refuse that outside development (use https)", cb)
			}
			if lerr == nil && loopbackHost(lhost) {
				note("callback %s names %s, and the gateway listens on loopback (%s): something in front of it (a proxy) must carry %s to it", cb, cu.Host, addr, cu.Host)
			}
		}
		if ok {
			note("callback: %s", cb)
		}
	}
	if c.Redirect == "" && lerr == nil && !loopbackHost(lhost) {
		note("no --oidc-redirect: the callback is /auth/callback on the address each browser used; every such address must be registered on the app (--oidc-redirect names one)")
	}

	if !online {
		note("the provider was not asked (--offline): its discovery document, the client and the callback are unchecked")
	} else if len(bad) == 0 {
		rp := oidclogin.New(oidclogin.Config{Issuer: c.Issuer, ClientID: c.ClientID, Redirect: c.Redirect})
		if pr, err := rp.Discover(ctx); err != nil {
			problem("the discovery document (%s/.well-known/openid-configuration): %v", strings.TrimSuffix(c.Issuer, "/"), err)
		} else {
			var d struct {
				Auth       string   `json:"authorization_endpoint"`
				Token      string   `json:"token_endpoint"`
				JWKS       string   `json:"jwks_uri"`
				Responses  []string `json:"response_types_supported"`
				Challenges []string `json:"code_challenge_methods_supported"`
				AuthMeths  []string `json:"token_endpoint_auth_methods_supported"`
			}
			if err := pr.Claims(&d); err != nil {
				problem("the discovery document: %v", err)
			} else {
				for _, f := range []struct{ name, v string }{{"authorization_endpoint", d.Auth}, {"token_endpoint", d.Token}, {"jwks_uri", d.JWKS}} {
					if f.v == "" {
						problem("the discovery document has no %s", f.name)
					}
				}
				if len(d.Responses) > 0 && !slices.Contains(d.Responses, "code") {
					problem("the provider does not offer the code flow (response_types_supported: %v)", d.Responses)
				}
				switch {
				case len(d.Challenges) == 0:
					note("the discovery document does not list code_challenge_methods_supported: PKCE (S256) is not confirmed")
				case !slices.Contains(d.Challenges, "S256"):
					problem("the provider does not offer PKCE S256 (code_challenge_methods_supported: %v)", d.Challenges)
				}
				if len(d.AuthMeths) > 0 && !slices.Contains(d.AuthMeths, "none") {
					note("token_endpoint_auth_methods_supported %v does not list \"none\": the app must be a public client (PKCE, no secret)", d.AuthMeths)
				}
				if len(bad) == 0 {
					note("discovery: %s/.well-known/openid-configuration answers, with the code flow", strings.TrimSuffix(c.Issuer, "/"))
					if err := rp.Preflight(ctx, cb); err != nil {
						problem("%v", err)
					} else {
						note("authorize: the provider took client %s with callback %s", c.ClientID, cb)
					}
				}
			}
		}
	}
	// What no check here can settle.
	note("not known from here: that the provider has %s registered as a redirect URI of client %s. "+
		"Zitadel refuses an unregistered one at the authorize step (checked above, when online); another provider may only say so on its page. "+
		"To be sure, look at the app's redirect URIs in the provider's console, or sign in once at %s",
		cb, c.ClientID, strings.TrimSuffix(cb, oidclogin.CallbackPath)+oidclogin.LoginPath)
	if len(bad) > 0 {
		return notes, errors.New("sign-in: " + strings.Join(bad, "; "))
	}
	return notes, nil
}

func loopbackHost(h string) bool {
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
