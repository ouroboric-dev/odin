package lock

import "syscall"

// unseen says whether no other program of the user may look at the files that this process has open: it is not dumpable.
func unseen() bool {
	dumpable, _, errno := syscall.Syscall(syscall.SYS_PRCTL, syscall.PR_GET_DUMPABLE, 0, 0)
	return errno == 0 && dumpable != 1
}
