// Command phase0 is the measurement tool of Stumble's Phase 0 (docs/phase0-results.md).
// It is a separate main package and not part of the stumble binary.
package main

import (
	"fmt"
	"io"
	"os"
)

const usage = `phase0 measures Go fingerprints and documentation references.

Usage:
  phase0 history -repo <path> [-include-tests] [-documented <refs.json>] [-out <file.json>]
  phase0 refs    -repo <path> [-out <file.json>]
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "history":
		err = runHistory(args[1:], stdout, stderr)
	case "refs":
		err = runRefs(args[1:], stdout, stderr)
	case "-h", "-help", "--help", "help":
		_, _ = fmt.Fprint(stdout, usage)
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "phase0: unknown subcommand %q\n\n%s", args[0], usage)
		return 2
	}
	if err != nil {
		if _, ok := err.(usageError); ok {
			_, _ = fmt.Fprintf(stderr, "phase0: %v\n\n%s", err, usage)
			return 2
		}
		_, _ = fmt.Fprintf(stderr, "phase0: %v\n", err)
		return 1
	}
	return 0
}

// usageError marks an invalid command line.
type usageError string

func (e usageError) Error() string { return string(e) }
