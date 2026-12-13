// Command tool prints its name and version. A task makes it the tool the product needs.
package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// version is the tool's version; a release sets it with -ldflags "-X main.version=...".
var version = "0.0.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is the program without the process: it reads its arguments, writes to stdout and stderr, and returns the
// exit code, so a test calls it as main does.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (len(args) == 1 && args[0] == "version") {
		if _, err := fmt.Fprintf(stdout, "tool %s\n", version); err != nil {
			return 1
		}
		return 0
	}
	// When standard error cannot be written either, the exit code is all that is left to say it.
	_, _ = fmt.Fprintf(stderr, "tool: unknown arguments %q\nusage: tool [version]\n", strings.Join(args, " "))
	return 2
}
