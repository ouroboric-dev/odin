//go:build !linux

package cli

import (
	"errors"
	"os"
)

// mark is detach_linux.go's: elsewhere a process cannot be marked, so no run waits.
func mark() error { return errors.New("on this system a process cannot be kept from other programs") }

// closeStd is detach_linux.go's: a process that cannot be marked never gets this far.
func closeStd(*os.File) error { return errors.New("not on this system") }

// closeInherited is detach_linux.go's: a process that cannot be marked never gets this far.
func closeInherited(map[int]bool) error { return errors.New("not on this system") }

// peerIsParent is detach_linux.go's. Here the peer of a socket is not asked for: a process that cannot be marked is
// refused right after.
func peerIsParent(int) bool { return true }
