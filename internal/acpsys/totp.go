package acpsys

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

// TOTP is RFC 6238 as authenticator apps do it: HMAC-SHA1, 6 digits, a
// 30-second step. A code is accepted one step either side of now, and a
// step once used (or any before it) is refused, so a code cannot be
// replayed; the last used step is kept with the secret.
const (
	TOTPDigits = 6
	TOTPStep   = 30
	TOTPSkew   = 1
	// TOTPSecretLen is the secret's length in bytes (160 bits, RFC 4226's
	// recommendation).
	TOTPSecretLen = 20
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// ParseTOTPSecret reads a base32 secret as authenticator apps show it.
func ParseTOTPSecret(s string) ([]byte, error) {
	b, err := b32.DecodeString(strings.ToUpper(strings.ReplaceAll(strings.TrimRight(s, "="), " ", "")))
	if err != nil || len(b) < 16 {
		return nil, errors.New("a TOTP secret is base32, at least 128 bits")
	}
	return b, nil
}

// TOTPSecretString is the secret in base32, as an otpauth:// URI carries it.
func TOTPSecretString(secret []byte) string { return b32.EncodeToString(secret) }

// HOTP is RFC 4226's code for counter.
func HOTP(secret []byte, counter uint64) string {
	var c [8]byte
	binary.BigEndian.PutUint64(c[:], counter)
	m := hmac.New(sha1.New, secret)
	m.Write(c[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1_000_000)
}

// TOTPCounter is the step at t.
func TOTPCounter(t time.Time) uint64 { return uint64(t.Unix()) / TOTPStep }

var (
	ErrTOTPWrong = errors.New("the authenticator code is wrong")
	ErrTOTPUsed  = errors.New("that authenticator code was used already; wait for the next one")
)

// CheckTOTP checks code at now against secret, refusing any step at or
// before last (the last one used). It returns the step to remember as
// used. Every candidate step is compared, in constant time, so the time
// taken does not say which step matched.
func CheckTOTP(secret []byte, code string, now time.Time, last uint64) (uint64, error) {
	code = strings.TrimSpace(strings.ReplaceAll(code, " ", ""))
	if len(code) != TOTPDigits {
		return 0, ErrTOTPWrong
	}
	cur := TOTPCounter(now)
	var match uint64
	found := 0
	for d := -TOTPSkew; d <= TOTPSkew; d++ {
		c := cur + uint64(int64(d))
		if subtle.ConstantTimeCompare([]byte(HOTP(secret, c)), []byte(code)) == 1 {
			match = c
			found = 1
		}
	}
	if found == 0 {
		return 0, ErrTOTPWrong
	}
	if match <= last {
		return 0, ErrTOTPUsed
	}
	return match, nil
}
