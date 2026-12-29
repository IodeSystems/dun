package harness

import (
	"context"
	"errors"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// A child may run on another logged-in provider than its parent (USER
// 2026-10-30: the session on the Claude API, its children on smaller models).

type askedFor struct{ provider, model string }

// startParentOn starts a root harness whose ClientFor records what it was
// asked for and builds kid on an endpoint named after the provider.
func startParentOn(t *testing.T, kid *scriptRunner, asked *[]askedFor) *Harness {
	t.Helper()
	testHome(t)
	dir := t.TempDir()
	h, err := Start(context.Background(), Config{
		Workspace: dir, Servers: []mcpserver.Server{}, Client: &scriptRunner{},
		Endpoint: Endpoint{URL: "http://claude.test/v1", Model: "big"},
		ClientFor: func(provider, model string) (ChildClient, error) {
			*asked = append(*asked, askedFor{provider, model})
			if provider == "gone" {
				return ChildClient{}, errors.New(`provider "gone" is not logged in`)
			}
			return ChildClient{Runner: kid, Endpoint: Endpoint{URL: "http://" + provider + ".test/v1", Model: model}}, nil
		},
		Providers:   []string{"claude", "local"},
		SessionFile: testSessionFile(t, dir),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}
