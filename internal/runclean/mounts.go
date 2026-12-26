package runclean

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// mountList is the kernel's list of the mounts that this process sees.
const mountList = "/proc/self/mountinfo"

// Mounts reads the mount points from the kernel's list.
func (probe) Mounts() ([]string, error) {
	f, err := os.Open(mountList)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	mounts, err := mountPoints(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", mountList, err)
	}
	return mounts, nil
}

// mountPoints is the mount point of each line of a mountinfo (proc_pid_mountinfo(5)): the fifth field. One
// space stands between two fields, and the kernel writes a space, a tab, a newline and a backslash of a path in octal and
// every other byte as it is, a no-break space and a carriage return too. A list with no line, or with a line of another form, is an error: a
// mount that this misses is a folder whose files a removal would take.
func mountPoints(r io.Reader) ([]string, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	var out []string
	for line := range strings.Lines(string(b)) {
		fields := strings.Split(strings.TrimSuffix(line, "\n"), " ") // strings.Fields would cut a path at a no-break space
		if len(fields) < 6 || !slices.Contains(fields[6:], "-") {
			return nil, fmt.Errorf("a line of a form that ygg does not know: %q", line)
		}
		at, err := unescape(fields[4])
		if err != nil || !filepath.IsAbs(at) {
			return nil, fmt.Errorf("a mount point of a form that ygg does not know: %q", fields[4])
		}
		out = append(out, at)
	}
	if len(out) == 0 {
		return nil, errors.New("it lists no mount")
	}
	return out, nil
}

// unescape is s with each \ooo, a byte in octal, as that byte.
func unescape(s string) (string, error) {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			out.WriteByte(s[i])
			continue
		}
		if i+4 > len(s) {
			return "", strconv.ErrSyntax
		}
		b, err := strconv.ParseUint(s[i+1:i+4], 8, 8)
		if err != nil {
			return "", err
		}
		out.WriteByte(byte(b))
		i += 3
	}
	return out.String(), nil
}

// mounted is why dir cannot be removed with what is in it, or "": something is mounted on it or below it, whose files a
// removal would take though they lie elsewhere, or that cannot be told. A bind mount has the device of the folder
// behind it, so the device does not tell; the kernel's list does.
func mounted(dir string, probe Probe) string {
	mounts, err := probe.Mounts()
	real := ""
	if err == nil {
		real, err = filepath.EvalSymlinks(dir) // the kernel names a mount by its way with no link
	}
	if err != nil {
		return fmt.Sprintf("cannot tell whether something is mounted in %s, whose files would go too: %s", quote(dir), quote(err.Error()))
	}
	for _, m := range mounts {
		if m == real || strings.HasPrefix(m, strings.TrimSuffix(real, "/")+"/") {
			return fmt.Sprintf("%s is a mount in %s, and a removal would take the files behind it: unmount it first", quote(m), quote(dir))
		}
	}
	return ""
}
