package cli

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/shutx-net/stumble/internal/config"
)

const initUsage = "stumble init"

// runInit creates .stumble/config.toml in the working directory. It never
// overwrites an existing file.
func runInit(env Env, _ string, args []string) int {
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	pos, code, done := parseFlags(env, flags, initUsage, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		return usageError(env, initUsage, "init takes no arguments")
	}
	dir := filepath.Join(env.Dir, ".stumble")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fail(env, "%v", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "config.toml"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fail(env, "%s already exists; not overwriting it", config.Path)
		}
		return fail(env, "%v", err)
	}
	_, werr := f.WriteString(config.DefaultTemplate)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fail(env, "write %s: %v", config.Path, werr)
	}
	_, _ = fmt.Fprintf(env.Stdout, "Created %s\n", config.Path)
	return 0
}
