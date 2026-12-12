package cli

import (
	"flag"
	"fmt"
	"strings"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/config"
)

const analyzersUsage = "stumble analyzers list"

// runAnalyzers implements `analyzers list`: every registered analyzer with the
// mode it runs in and its capabilities, then the configured analyzers this
// build does not have.
func runAnalyzers(env Env, root string, args []string) int {
	flags := flag.NewFlagSet("analyzers", flag.ContinueOnError)
	pos, code, done := parseFlags(env, flags, analyzersUsage, args)
	if done {
		return code
	}
	if len(pos) != 1 || pos[0] != "list" {
		return usageError(env, analyzersUsage, "analyzers takes the subcommand list")
	}
	cfg, err := config.Load(root)
	if err != nil {
		return fail(env, "%v", err)
	}
	reg, err := env.registry()
	if err != nil {
		return fail(env, "%v", err)
	}
	for _, a := range reg.Analyzers() {
		info := a.Info()
		setting := cfg.Analyzers[info.Name]
		mode, fallback := analyzer.EffectiveMode(setting.Mode)
		line := fmt.Sprintf("%s  %s  mode=%s  required=%t", info.Name, info.Version, mode, setting.Required)
		if fallback {
			line += "  (precise requested; using syntactic)"
		}
		c := info.Capabilities
		_, _ = fmt.Fprintln(env.Stdout, line)
		_, _ = fmt.Fprintf(env.Stdout, "  languages=%s  extensions=%s  fingerprint_schema=%d\n",
			strings.Join(info.Languages, ","), strings.Join(info.Extensions, ","), info.FingerprintSchemaVersion)
		_, _ = fmt.Fprintf(env.Stdout, "  symbol_index=%t signature_fingerprint=%t body_fingerprint=%t dependency_graph=%t type_resolution=%t\n",
			c.SymbolIndex, c.SignatureFingerprint, c.BodyFingerprint, c.DependencyGraph, c.TypeResolution)
	}
	for _, name := range cfg.AnalyzerNames() {
		if _, ok := reg.Info(name); !ok {
			_, _ = fmt.Fprintf(env.Stdout, "%s  (not available)\n", name)
		}
	}
	return 0
}
