package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/pairing"
	"github.com/iodesystems/dun/internal/relay"
	"github.com/iodesystems/std/testwait"
	"github.com/skip2/go-qrcode"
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
	_, err = pairShow(testwait.Ctx(t), &out, strings.NewReader(""), true, old.URL, "box", h)
	if !errors.Is(err, pairing.ErrNoPairFor) || out.Len() != 0 {
		t.Fatalf("%v; printed %q", err, out.String())
	}
}

// The QR's colors are explicit: black on white, never the terminal's
// own; a 2-module white quiet zone; each line two module rows, reset at
// its end. Decoded back, its modules are the encoder's.
func TestTerminalQR(t *testing.T) {
	text := "https://dun.example/#pair=AAAAAAAAAAAAAAAAAAAAAA"
	q := terminalQR(text)
	enc, _ := qrcode.New(text, qrcode.Medium)
	enc.DisableBorder = true
	bits := enc.Bitmap()
	n := len(bits) + 2*qrQuiet
	lines := strings.Split(strings.TrimSuffix(q, "\n"), "\n")
	if len(lines) != (n+1)/2 {
		t.Fatalf("%d lines for %d module rows", len(lines), n)
	}
	cell := regexp.MustCompile("\x1b\\[(30|97);(40|107)m▀")
	rows := make([][]bool, 0, n+1)
	for i, l := range lines {
		if !strings.HasSuffix(l, "\x1b[0m") {
			t.Fatalf("line %d does not reset its colors", i)
		}
		cs := cell.FindAllStringSubmatch(l, -1)
		if len(cs) != n || cell.ReplaceAllString(strings.TrimSuffix(l, "\x1b[0m"), "") != "" {
			t.Fatalf("line %d: %d cells, or a cell without both colors", i, len(cs))
		}
		top, bot := make([]bool, n), make([]bool, n)
		for x, c := range cs {
			top[x], bot[x] = c[1] == "30", c[2] == "40"
		}
		rows = append(rows, top, bot)
	}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			in := y >= qrQuiet && x >= qrQuiet && y < qrQuiet+len(bits) && x < qrQuiet+len(bits)
			want := in && bits[y-qrQuiet][x-qrQuiet]
			if rows[y][x] != want {
				t.Fatalf("module %d,%d: dark %v, want %v (quiet zone %v)", y, x, rows[y][x], want, !in)
			}
		}
	}
}

// ANSI off (--qr plain, NO_COLOR, stdout not a terminal): the link only.
func TestPairShowPlain(t *testing.T) {
	rs := httptest.NewServer(relay.New(nil))
	t.Cleanup(rs.Close)
	h, _ := acpsys.OpenHost(t.TempDir())
	ctx, cancel := context.WithCancel(testwait.Ctx(t))
	var out syncBuf
	done := make(chan error, 1)
	go func() {
		_, err := pairShow(ctx, &out, strings.NewReader(""), false, rs.URL, "box", h)
		done <- err
	}()
	testwait.Until(t, "the link printed", 0, func() bool { return strings.Contains(out.String(), "/#pair=") })
	cancel()
	<-done
	got := out.String()
	if strings.Contains(got, "\x1b[") || strings.ContainsAny(got, "▀▄█") || !strings.Contains(got, "open this link there:") {
		t.Fatalf("%q", got)
	}
}

// syncBuf is a bytes.Buffer two goroutines share.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
