// Package cli implements the stumble commands. Run is the single entry point;
// it takes its environment explicitly so tests can call it in-process.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/analyzer/builtin"
)

// Env is the environment of one invocation.
type Env struct {
	// Dir is the working directory.
	Dir            string
	Stdout, Stderr io.Writer
	// Analyzers are the analyzers of the run. Nil means the built-in
	// analyzers; an empty, non-nil slice means none. Tests use it to plug in
	// a test analyzer without touching the engine.
	Analyzers []analyzer.Analyzer
}

// registry builds the analyzer registry of the invocation.
func (e Env) registry() (*analyzer.Registry, error) {
	analyzers := e.Analyzers
	if analyzers == nil {
		analyzers = builtin.Analyzers()
	}
	return analyzer.New(analyzers...)
}

type command struct {
	name    string
	summary string
	// needsRoot commands run inside a repository that has a .stumble directory.
	needsRoot bool
	run       func(env Env, root string, args []string) int
}

var commands = []command{
	{name: "init", summary: "create .stumble/config.toml", run: runInit},
	{name: "analyzers", summary: "list the analyzers and their capabilities", needsRoot: true, run: runAnalyzers},
	{name: "discover", summary: "list the references found in documents and how they resolve (writes nothing)", needsRoot: true, run: runDiscover},
	{name: "record", summary: "record uniquely resolved references in baseline.lock (--update retargets moved ones)", needsRoot: true, run: runRecord},
	{name: "accept", summary: "accept the reviewed state of named links in baseline.lock (--section for changed sections)", needsRoot: true, run: runAccept},
	{name: "status", summary: "show unrecorded references, unreviewed links and files no analyzer covers (writes nothing)", needsRoot: true, run: runStatus},
	{name: "context", summary: "show the sections and diagnostics related to source files or symbols (writes nothing)", needsRoot: true, run: runContext},
	{name: "check", summary: "check documentation references (writes nothing)", needsRoot: true, run: runCheck},
}

// Run executes one stumble command and returns the process exit code:
// 0 for success, 1 for a policy violation, 2 for usage, configuration and
// run errors.
func Run(env Env, args []string) int {
	if len(args) == 0 {
		printUsage(env.Stderr)
		return 2
	}
	switch args[0] {
	case "help", "-h", "--help":
		printUsage(env.Stdout)
		return 0
	}
	for _, c := range commands {
		if c.name != args[0] {
			continue
		}
		root := ""
		if c.needsRoot {
			var ok bool
			root, ok = findRoot(env.Dir)
			if !ok {
				return fail(env, "no .stumble directory found in %s or any parent; run stumble init", env.Dir)
			}
		}
		return c.run(env, root, args[1:])
	}
	_, _ = fmt.Fprintf(env.Stderr, "stumble: unknown command %q\n\n", args[0])
	printUsage(env.Stderr)
	return 2
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "usage: stumble <command> [flags]")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "commands:")
	for _, c := range commands {
		_, _ = fmt.Fprintf(w, "  %-11s%s\n", c.name, c.summary)
	}
}

// fail prints "stumble: <message>" to stderr and returns the exit code 2.
func fail(env Env, format string, a ...any) int {
	_, _ = fmt.Fprintf(env.Stderr, "stumble: "+format+"\n", a...)
	return 2
}

// usageError reports a misuse of a command and returns the exit code 2.
func usageError(env Env, usage, msg string) int {
	_, _ = fmt.Fprintf(env.Stderr, "stumble: %s\nusage: %s\n", msg, usage)
	return 2
}

// findRoot returns the nearest directory, starting at dir and walking up,
// that contains a .stumble directory.
func findRoot(dir string) (string, bool) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	for {
		if info, err := os.Stat(filepath.Join(dir, ".stumble")); err == nil && info.IsDir() {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// parseFlags parses args with fs, accepting flags before and after
// positional arguments ("accept <id> --flag") and both -flag and --flag. All
// arguments after a "--" are positional.
func parseFlags(env Env, fs *flag.FlagSet, usage string, args []string) (positional []string, code int, done bool) {
	fs.SetOutput(io.Discard)
	for {
		err := fs.Parse(args)
		if errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprintf(env.Stdout, "usage: %s\n", usage)
			return nil, 0, true
		}
		if err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "stumble: %v\nusage: %s\n", err, usage)
			return nil, 2, true
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional, 0, false
		}
		if consumed := len(args) - len(rest); consumed > 0 && args[consumed-1] == "--" {
			return append(positional, rest...), 0, false
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}
