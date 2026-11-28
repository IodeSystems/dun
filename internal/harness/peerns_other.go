//go:build !linux

package harness

import "net"

// peerInOtherMountNS: no mount namespaces here; the token decides.
func peerInOtherMountNS(net.Conn) bool { return false }
