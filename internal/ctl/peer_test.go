package ctl

import (
	"os"
	"testing"
)

// OtherMountNS: this process is in its own mount namespace; a pid that
// does not read is not taken as another's.
func TestOtherMountNSSelf(t *testing.T) {
	if OtherMountNS(os.Getpid()) {
		t.Error("this process read as in another mount namespace")
	}
	if OtherMountNS(-1) {
		t.Error("an unread pid read as in another mount namespace")
	}
}
