package lock

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ProcStart returns when process pid started, in clock ticks since boot (field 22 of /proc/<pid>/stat), or 0 when the
// process does not exist or that cannot be read.
func ProcStart(pid int) uint64 {
	fields := ProcStat(pid)
	if len(fields) < 20 {
		return 0
	}
	n, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// ProcStat returns the fields of /proc/<pid>/stat from field 3 (the state) on, or nil.
func ProcStat(pid int) []string {
	b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return nil
	}
	// The command name (field 2) is in parentheses and may hold spaces; fields from 3 follow it.
	i := bytes.LastIndexByte(b, ')')
	if i < 0 {
		return nil
	}
	return strings.Fields(string(b[i+1:]))
}
