package cli

import (
	"fmt"
	"os"
	"strconv"
	"syscall"
)

// mark keeps the memory of this process from the other programs of its user: it is not dumpable, so none attaches to it or
// reads its /proc, and the kernel writes no core of it. The soft core limit is 0 as a second guard; the hard one stays, so
// that a program that this one starts (the container engine, git) can still set its own.
func mark() error {
	if _, _, errno := syscall.Syscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); errno != 0 {
		return fmt.Errorf("the process cannot be marked as not dumpable: %w", errno)
	}
	var limit syscall.Rlimit
	err := syscall.Getrlimit(syscall.RLIMIT_CORE, &limit)
	if err == nil {
		limit.Cur = 0
		err = syscall.Setrlimit(syscall.RLIMIT_CORE, &limit)
	}
	if err != nil {
		return fmt.Errorf("the core limit cannot be set to 0: %w", err)
	}
	return nil
}

// closeStd closes the three standard streams: each is null from here on.
func closeStd(null *os.File) error {
	for fd := range 3 {
		if err := syscall.Dup3(int(null.Fd()), fd, 0); err != nil {
			return err
		}
	}
	return nil
}

// closeInherited has the next programs that this process starts get none of the files that its caller left open beside
// the three standard ones, but those in keep: the second process stays for hours, and would keep a caller's lock or pipe that long. The
// files that Go opened are so already.
func closeInherited(keep map[int]bool) error {
	open, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return fmt.Errorf("the files that are open cannot be listed: %w", err)
	}
	for _, e := range open {
		if fd, err := strconv.Atoi(e.Name()); err == nil && fd > 2 && !keep[fd] {
			syscall.CloseOnExec(fd)
		}
	}
	return nil
}

// peerIsParent says whether the socket at fd was made by the process that started this one.
func peerIsParent(fd int) bool {
	cred, err := syscall.GetsockoptUcred(fd, syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	return err == nil && int(cred.Pid) == os.Getppid()
}
