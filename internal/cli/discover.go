package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/engine"
	"github.com/shutx-net/stumble/internal/reference"
)

const discoverUsage = "stumble discover"

// runDiscover lists the inline-code references of every document with their
// form, resolution state and targets. It writes no file.
func runDiscover(env Env, root string, args []string) int {
	flags := flag.NewFlagSet("discover", flag.ContinueOnError)
	pos, code, done := parseFlags(env, flags, discoverUsage, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		return usageError(env, discoverUsage, "discover takes no arguments")
	}
	cfg, err := config.Load(root)
	if err != nil {
		return fail(env, "%v", err)
	}
	reg, err := env.registry()
	if err != nil {
		return fail(env, "%v", err)
	}
	out, err := engine.Execute(root, cfg, engine.WithRegistry(reg))
	if err != nil {
		return fail(env, "%v", err)
	}
	if err := renderDiscover(env.Stdout, out.References); err != nil {
		return fail(env, "write output: %v", err)
	}
	return 0
}

func renderDiscover(w io.Writer, refs engine.References) error {
	var b strings.Builder
	doc, section := "", ""
	var resolved, ambiguous, unresolved int
	for _, r := range refs.All {
		switch r.State {
		case reference.StateResolved:
			resolved++
		case reference.StateAmbiguous:
			ambiguous++
		case reference.StateUnresolved:
			unresolved++
		}
		if r.Document != doc {
			if doc != "" {
				b.WriteByte('\n')
			}
			doc, section = r.Document, ""
			b.WriteString(doc + "\n")
		}
		if r.Section != section {
			section = r.Section
			b.WriteString("  " + section + "\n")
		}
		fmt.Fprintf(&b, "    %s:%d  %s  %s  `%s`", r.Document, r.Line, r.Form, r.State, r.Text)
		if r.State == reference.StateResolved {
			b.WriteString(" -> " + discoverTarget(r.Targets[0]))
		}
		if !r.Reported {
			b.WriteString(" (not reported)")
		}
		if len(r.Lines) > 1 {
			word := "lines"
			if len(r.Lines) == 2 {
				word = "line"
			}
			b.WriteString(" (also " + word + " " + joinInts(r.Lines[1:]) + ")")
		}
		b.WriteByte('\n')
		if r.State == reference.StateAmbiguous {
			for _, t := range r.Targets {
				b.WriteString("        " + discoverTarget(t) + "\n")
			}
		}
	}
	if doc != "" {
		b.WriteByte('\n')
	}
	s := refs.Skipped
	fmt.Fprintf(&b, "%s: %d resolved, %d ambiguous, %d unresolved; %d skipped (%d outside repository, %d URLs, %d excluded)\n",
		pluralN(len(refs.All), "reference"), resolved, ambiguous, unresolved,
		s.Total(), s.OutsideRepository, s.URL, s.Excluded)
	_, err := io.WriteString(w, b.String())
	return err
}

// discoverTarget renders a target: the symbol ID with its location, or a path.
func discoverTarget(t reference.Target) string {
	if t.ID == "" {
		return t.Path
	}
	if t.Path == "" {
		return t.ID
	}
	if t.Line > 0 {
		return fmt.Sprintf("%s  %s:%d", t.ID, t.Path, t.Line)
	}
	return t.ID + "  " + t.Path
}

func joinInts(v []int) string {
	parts := make([]string, len(v))
	for i, n := range v {
		parts[i] = fmt.Sprint(n)
	}
	return strings.Join(parts, ", ")
}

func pluralN(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}
