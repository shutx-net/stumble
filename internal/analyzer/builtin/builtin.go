// Package builtin lists the analyzers compiled into the stumble binary. It is
// the only non-test place that imports a concrete analyzer, so the engine
// stays free of any language.
package builtin

import (
	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/analyzer/goanalyzer"
)

// Analyzers returns the built-in analyzers.
func Analyzers() []analyzer.Analyzer {
	return []analyzer.Analyzer{goanalyzer.New()}
}
