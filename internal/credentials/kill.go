package credentials

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// killTree kills p and the processes it started that are still below it, such as the secret tool that a script runs.
// The command gets no process group of its own to kill: it would leave the terminal's foreground group, and a tool
// that asks for a passphrase on the terminal would then be stopped.
func killTree(p *os.Process) error {
	// Each process is stopped before its children are looked for, so that it starts no more.
	if err := p.Signal(syscall.SIGSTOP); err != nil {
		return err
	}
	found := []int{p.Pid}
	for i := 0; i < len(found); i++ {
		for _, child := range childrenOf(found[i]) {
			if !slices.Contains(found, child) && syscall.Kill(child, syscall.SIGSTOP) == nil {
				found = append(found, child)
			}
		}
	}
	for _, pid := range found[1:] {
		_ = syscall.Kill(pid, syscall.SIGKILL) // one that has ended meanwhile is what was wanted
	}
	return p.Kill()
}

// childrenOf reads the processes whose parent is pid from /proc.
func childrenOf(pid int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil // no /proc: p alone is killed
	}
	var out []int
	for _, e := range entries {
		child, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// The name, in parentheses, may hold anything: the state and the parent follow its last one.
		fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		if len(fields) > 1 && fields[1] == strconv.Itoa(pid) {
			out = append(out, child)
		}
	}
	return out
}
