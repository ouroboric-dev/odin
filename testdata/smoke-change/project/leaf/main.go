// Command hello greets the world. It is Example Studio's smallest tool.
package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is the program without the process: it reads its arguments, writes to stdout and stderr, and returns the
// exit code, so a test calls it as main does.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		if _, err := fmt.Fprintln(stdout, "Hello, world!"); err != nil {
			return 1
		}
		return 0
	}
	// When standard error cannot be written either, the exit code is all that is left to say it.
	_, _ = fmt.Fprintf(stderr, "hello: unknown arguments %q\nusage: hello\n", strings.Join(args, " "))
	return 2
}
