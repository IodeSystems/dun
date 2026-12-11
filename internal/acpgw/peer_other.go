//go:build !linux

package acpgw

import (
	"crypto/rand"
	"net"
)

// checkPeer: the socket is 0600 in a 0700 directory; no peer check here.
func checkPeer(net.Conn, uint32) error { return nil }

func randRead(b []byte) (int, error) { return rand.Read(b) }
