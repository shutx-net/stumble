package cli

import (
	"cmp"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/engine"
	"github.com/shutx-net/stumble/internal/reference"
)

const statusUsage = "stumble status"

// runStatus prints an overview of the state of the repository: what is not
// recorded or reviewed yet and what the analyzers do not cover. It writes no
// file.
func runStatus(env Env, root string, args []string) int {
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	pos, code, done := parseFlags(env, flags, statusUsage, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		return usageError(env, statusUsage, "status takes no arguments")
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
	if _, err := io.WriteString(env.Stdout, renderStatus(out)); err != nil {
		return fail(env, "write output: %v", err)
	}
	return 0
}

// statusWriter prints "label: value" lines whose values line up.
type statusWriter struct {
	b strings.Builder
}

const statusLabelWidth = 30

func (w *statusWriter) line(indent int, label string, value any) {
	prefix := strings.Repeat("  ", indent)
	fmt.Fprintf(&w.b, "%s%-*s%v\n", prefix, statusLabelWidth-len(prefix), label+":", value)
}

func (w *statusWriter) heading(label string) {
	w.b.WriteString(label + ":\n")
}

func renderStatus(out *engine.Output) string {
	var w statusWriter
	w.line(0, "documents", len(out.Documents))

	trackable, untrackable := 0, 0
	for _, doc := range out.Documents {
		for _, s := range doc.Sections() {
			if s.Trackable {
				trackable++
			} else {
				untrackable++
			}
		}
	}
	w.line(0, "sections", trackable+untrackable)
	w.line(1, "trackable", trackable)
	w.line(1, "untrackable", untrackable)

	var recorded, broken, unrecorded, unresolved, ambiguous int
	for _, r := range out.Records {
		if !r.Appears || r.Suppressed {
			continue
		}
		switch {
		case r.Gone:
			broken++
		case !r.Incomplete:
			recorded++
		}
	}
	for _, r := range out.References.All {
		if len(r.Unrecorded) == 0 || !r.Reported {
			continue
		}
		switch r.State {
		case reference.StateResolved:
			unrecorded++
		case reference.StateAmbiguous:
			ambiguous++
		default:
			unresolved++
		}
	}
	w.heading("references")
	w.line(1, "recorded", recorded)
	w.line(1, "unrecorded", unrecorded)
	w.line(1, "unresolved", unresolved)
	w.line(1, "ambiguous", ambiguous)
	w.line(1, "broken", broken)

	w.line(0, "unreported bare identifiers", out.Report.UnreportedBare.Total())
	w.line(1, "ambiguous", out.Report.UnreportedBare.Ambiguous)
	w.line(1, "unresolved", out.Report.UnreportedBare.Unresolved)

	w.line(0, "suppressed", out.Report.Suppressed)

	skipped := out.Report.Skipped
	w.line(0, "skipped", skipped.Total())
	w.line(1, "outside repository", skipped.OutsideRepository)
	w.line(1, "URLs", skipped.URL)
	w.line(1, "excluded", skipped.Excluded)

	var accepted, unreviewed, stale, brokenLinks, incomplete int
	for _, ev := range out.Links {
		switch ev.Status {
		case engine.LinkCurrent:
			accepted++
		case engine.LinkUnreviewed:
			unreviewed++
		case engine.LinkStaleCode, engine.LinkStaleDocument, engine.LinkStaleBoth:
			stale++
		case engine.LinkBroken:
			brokenLinks++
		case engine.LinkIncomplete:
			incomplete++
		}
	}
	w.line(0, "links", len(out.Links))
	w.line(1, "accepted", accepted)
	w.line(1, "unreviewed", unreviewed)
	w.line(1, "stale", stale)
	w.line(1, "broken", brokenLinks)
	w.line(1, "incomplete", incomplete)

	w.heading("analyzers")
	symbols := map[string]int{}
	covered := map[string]bool{}
	for _, r := range out.Analysis.Outcome.Runs {
		symbols[r.Info.Name] = len(r.Result.Symbols)
		for _, ext := range r.Info.Extensions {
			covered[ext] = true
		}
	}
	if len(out.Report.Analyzers) == 0 {
		w.b.WriteString("  (none)\n")
	}
	for _, a := range out.Report.Analyzers {
		w.line(1, a.Name, fmt.Sprintf("mode=%s status=%s symbols=%d", a.Mode, a.Status, symbols[a.Name]))
	}

	byExt := map[string]int{}
	total := 0
	for _, f := range out.Files {
		if out.Documents[f] != nil {
			continue
		}
		ext := fileExtension(f)
		if ext != "" && covered[ext] {
			continue
		}
		if ext == "" {
			ext = "(none)"
		}
		byExt[ext]++
		total++
	}
	type extCount struct {
		ext   string
		count int
	}
	var exts []extCount
	for e, n := range byExt {
		exts = append(exts, extCount{e, n})
	}
	slices.SortFunc(exts, func(a, b extCount) int {
		return cmp.Or(cmp.Compare(b.count, a.count), cmp.Compare(a.ext, b.ext))
	})
	w.line(0, "files without analyzer", total)
	for _, e := range exts {
		w.line(1, e.ext, e.count)
	}
	return w.b.String()
}

// fileExtension returns the extension of the file name with its dot, or "".
// A leading dot does not start an extension (".gitignore").
func fileExtension(p string) string {
	base := p
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		return base[i:]
	}
	return ""
}
