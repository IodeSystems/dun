//go:build updatetest

package main

import (
	"fmt"
	"net/url"
	"os"
)

// The end-to-end test's build (go build -tags release,updatetest): the
// release key and URL come from the environment, so a fake release signed
// with a throwaway key, served on 127.0.0.1, can be installed and updated
// from. make dist never sets this tag; a release binary cannot be pointed
// elsewhere. Plain http is allowed to a loopback address only.
func updateSource() (keys, manifestURL string, allowHTTP bool) {
	keys, manifestURL = os.Getenv("DUN_ACP_TEST_RELEASE_KEY"), os.Getenv("DUN_ACP_TEST_MANIFEST_URL")
	if keys == "" || manifestURL == "" {
		fmt.Fprintln(os.Stderr, "dun-acp (updatetest build): DUN_ACP_TEST_RELEASE_KEY and DUN_ACP_TEST_MANIFEST_URL are required")
		os.Exit(2)
	}
	u, err := url.Parse(manifestURL)
	allowHTTP = err == nil && u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost")
	return keys, manifestURL, allowHTTP
}

// channelSources are DUN_ACP_TEST_RC_MANIFEST_URL and
// DUN_ACP_TEST_UNSTABLE_MANIFEST_URL in the end-to-end test's build ("": no
// such channel); plain http to a loopback address only, as above.
func channelSources() (rcURL, unstableURL string) {
	return os.Getenv("DUN_ACP_TEST_RC_MANIFEST_URL"), os.Getenv("DUN_ACP_TEST_UNSTABLE_MANIFEST_URL")
}
