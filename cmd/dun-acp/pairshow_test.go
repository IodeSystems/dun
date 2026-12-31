package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/pairing"
	"github.com/iodesystems/std/testwait"
)

// pair with no code and no terminal: refused before anything is asked of
// the relay, in words that say to run it in a terminal.
func TestPairNoCodeNoTerminal(t *testing.T) {
	old := fromTerminal
	fromTerminal = func() bool { return false }
	t.Cleanup(func() { fromTerminal = old })
	err := pair(t.TempDir(), []string{"--relay", "http://127.0.0.1:1"})
	if !errors.Is(err, errNoTerminal) || !strings.Contains(err.Error(), "run it in a terminal") {
		t.Fatalf("%v", err)
	}
}

// A relay without pair_for: no QR, and the words name the other way.
func TestPairShowNoPairFor(t *testing.T) {
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"hostless":true}`))
	}))
	t.Cleanup(old.Close)
	h, err := acpsys.OpenHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, err = pairShow(testwait.Ctx(t), &out, strings.NewReader(""), old.URL, "box", h)
	if !errors.Is(err, pairing.ErrNoPairFor) || out.Len() != 0 {
		t.Fatalf("%v; printed %q", err, out.String())
	}
}

// The QR is drawn in half blocks, one line per two module rows.
func TestTerminalQR(t *testing.T) {
	q := terminalQR("https://dun.example/#pair=AAAAAAAAAAAAAAAAAAAAAA")
	lines := strings.Split(strings.TrimSuffix(q, "\n"), "\n")
	if len(lines) < 10 || !strings.ContainsAny(q, "█▀▄") {
		t.Fatalf("%q", q)
	}
}
