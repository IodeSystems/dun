//go:build !linux

package ctl

import (
	"context"
	"net"
)

// waitHangup: off Linux a read's EOF is taken as the close (a client that
// half-closes after its request is cancelled; docs/mcpx-protocol.md).
func waitHangup(context.Context, net.Conn) {}
