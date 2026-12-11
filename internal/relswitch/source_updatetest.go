//go:build updatetest

package relswitch

import (
	"fmt"
	"net/url"
	"os"
)

// The end-to-end test's build (go build -tags release,updatetest): the
// release key and URL come from DUN_TEST_RELEASE_KEY and
// DUN_TEST_MANIFEST_URL, so dun update can be run against a fake release
// signed with a throwaway key on 127.0.0.1. make dist never sets this tag.
// Plain http is allowed to a loopback address only.
func source() (keys, manifestURL string, allowHTTP bool) {
	keys, manifestURL = os.Getenv("DUN_TEST_RELEASE_KEY"), os.Getenv("DUN_TEST_MANIFEST_URL")
	if keys == "" || manifestURL == "" {
		fmt.Fprintln(os.Stderr, "dun (updatetest build): DUN_TEST_RELEASE_KEY and DUN_TEST_MANIFEST_URL are required")
		os.Exit(2)
	}
	u, err := url.Parse(manifestURL)
	allowHTTP = err == nil && u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost")
	return keys, manifestURL, allowHTTP
}
