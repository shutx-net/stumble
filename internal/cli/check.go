package cli

import (
	"flag"

	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/engine"
)

const checkUsage = "stumble check [--format text|json]"

// runCheck checks the repository and renders the report. It writes no file.
func runCheck(env Env, root string, args []string) int {
	flags := flag.NewFlagSet("check", flag.ContinueOnError)
	format := flags.String("format", "text", "output format: text or json")
	pos, code, done := parseFlags(env, flags, checkUsage, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		return usageError(env, checkUsage, "check takes no arguments")
	}
	if *format != "text" && *format != "json" {
		return usageError(env, checkUsage, "unknown format \""+*format+"\" (want text or json)")
	}
	cfg, err := config.Load(root)
	if err != nil {
		return fail(env, "%v", err)
	}
	reg, err := env.registry()
	if err != nil {
		return fail(env, "%v", err)
	}
	report, err := engine.Run(root, cfg, engine.WithRegistry(reg))
	if err != nil {
		return fail(env, "%v", err)
	}
	if *format == "json" {
		err = diag.RenderJSON(env.Stdout, report)
	} else {
		err = diag.RenderText(env.Stdout, report)
	}
	if err != nil {
		return fail(env, "write output: %v", err)
	}
	return diag.ExitCode(report, cfg.FailOn, false)
}
