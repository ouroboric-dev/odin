package cli

import (
	"os"
	"syscall"
	"unsafe"
)

// fileIsTerminal asks for the terminal settings of f: only a terminal has them.
func fileIsTerminal(f *os.File) bool {
	conn, err := f.SyscallConn() // not Fd, which would leave the file blocking
	if err != nil {
		return false
	}
	var settings syscall.Termios
	var errno syscall.Errno
	err = conn.Control(func(fd uintptr) {
		//nolint:gosec // the ioctl takes the address of a termios
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCGETA, uintptr(unsafe.Pointer(&settings)))
	})
	return err == nil && errno == 0
}
