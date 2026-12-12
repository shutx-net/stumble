package cli

import (
	"flag"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/shutx-net/stumble/internal/baseline"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/engine"
	"github.com/shutx-net/stumble/internal/markdown"
)

const acceptUsage = "stumble accept <link-id>... [--doc-still-accurate]\n       stumble accept --section <section-id>"

// runAccept records the reviewed state of the named links in baseline.lock
// (init-plan section 9.3). It has no form that accepts every link: the links
// are always named, directly or through one section. Nothing is written when
// any link is refused.
func runAccept(env Env, root string, args []string) int {
	flags := flag.NewFlagSet("accept", flag.ContinueOnError)
	section := flags.String("section", "", "accept the links whose section alone changed")
	still := flags.Bool("doc-still-accurate", false, "confirm that the section still describes the changed code")
	pos, code, done := parseFlags(env, flags, acceptUsage, args)
	if done {
		return code
	}
	sectionSet := false
	flags.Visit(func(f *flag.Flag) { sectionSet = sectionSet || f.Name == "section" })
	switch {
	case sectionSet && (len(pos) > 0 || *section == "" || strings.TrimSpace(*section) == ""):
		return usageError(env, acceptUsage, "--section takes one section ID and no link IDs")
	case sectionSet && *still:
		return usageError(env, acceptUsage, "--doc-still-accurate applies to link IDs, not to --section")
	case !sectionSet && len(pos) == 0:
		return usageError(env, acceptUsage, "name the links to accept; there is no way to accept every link")
	}
	for _, id := range pos {
		if strings.TrimSpace(id) == "" {
			return usageError(env, acceptUsage, "empty link ID")
		}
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
	byID := map[string]*engine.LinkEval{}
	for _, ev := range out.Links {
		byID[ev.Link.ID] = ev
	}

	var selected []*engine.LinkEval
	var skipped []string
	if sectionSet {
		id, err := resolveSection(out, *section)
		if err != nil {
			return fail(env, "%v", err)
		}
		for _, ev := range out.Links {
			if ev.Link.Section != id {
				continue
			}
			if ev.Status == engine.LinkStaleDocument {
				selected = append(selected, ev)
			} else {
				skipped = append(skipped, fmt.Sprintf("Skipped %s: %s", ev.Link.ID, skipReason(ev)))
			}
		}
		slices.SortFunc(selected, func(a, b *engine.LinkEval) int { return strings.Compare(a.Link.ID, b.Link.ID) })
		slices.Sort(skipped)
	} else {
		seen := map[string]bool{}
		for _, id := range pos {
			ev, ok := byID[id]
			if !ok {
				return fail(env, "unknown link %q (links are defined in .stumble/links.toml)", id)
			}
			if !seen[id] {
				seen[id] = true
				selected = append(selected, ev)
			}
		}
	}

	var refusals, already []string
	var accepted []*engine.LinkEval
	for _, ev := range selected {
		if ev.Status == engine.LinkCurrent {
			already = append(already, ev.Link.ID+": already accepted")
			continue
		}
		if reason := refusal(ev, *still); reason != "" {
			refusals = append(refusals, reason)
			continue
		}
		accepted = append(accepted, ev)
	}
	for _, s := range skipped {
		_, _ = fmt.Fprintln(env.Stdout, s)
	}
	if len(refusals) > 0 {
		_, _ = fmt.Fprintln(env.Stderr, strings.Join(refusals, "\n\n"))
		_, _ = fmt.Fprintln(env.Stderr, "\nstumble: nothing was accepted; baseline.lock is unchanged.")
		return 1
	}
	for _, s := range already {
		_, _ = fmt.Fprintln(env.Stdout, s)
	}
	if len(accepted) == 0 {
		if sectionSet {
			_, _ = fmt.Fprintln(env.Stderr, "stumble: no link of this section can be accepted by section; accept the others by link ID.")
			return 1
		}
		return 0
	}
	if err := writeAccepted(root, out, accepted); err != nil {
		return fail(env, "%v", err)
	}
	for _, ev := range accepted {
		_, _ = fmt.Fprintf(env.Stdout, "Accepted %s\n", ev.Link.ID)
	}
	return 0
}

// writeAccepted stores the current state of the links. The references and the
// states of the other links stay as they are, except that states of link IDs
// that links.toml no longer defines are dropped.
func writeAccepted(root string, out *engine.Output, accepted []*engine.LinkEval) error {
	lock := *out.Lock
	lock.Accepted = nil
	defined := map[string]bool{}
	for _, ev := range out.Links {
		defined[ev.Link.ID] = true
	}
	replaced := map[string]bool{}
	for _, ev := range accepted {
		replaced[ev.Link.ID] = true
		lock.Accepted = append(lock.Accepted, ev.NewAccepted())
	}
	kept := map[string]bool{}
	for _, a := range out.Lock.Accepted {
		if defined[a.Link] && !replaced[a.Link] && !kept[a.Link] {
			kept[a.Link] = true
			lock.Accepted = append(lock.Accepted, a)
		}
	}
	return baseline.Write(root, &lock)
}

// refusal returns why a link that has changed cannot be accepted now, or "".
func refusal(ev *engine.LinkEval, stillAccurate bool) string {
	id := ev.Link.ID
	switch ev.Status {
	case engine.LinkBroken:
		return fmt.Sprintf("Refused %s: %s A broken reference is not accepted.", id, ev.Reason)
	case engine.LinkIncomplete:
		return fmt.Sprintf("Refused %s: %s An incomplete analysis is not accepted.", id, ev.Reason)
	}
	if ev.SectionBroken {
		return fmt.Sprintf("Refused %s: the section %s has broken references; fix them first (see stumble check).", id, ev.Link.Section)
	}
	if ev.Status == engine.LinkStaleCode && !stillAccurate {
		var b strings.Builder
		fmt.Fprintf(&b, "Refused %s: only the code changed since acceptance (%s); the section is unchanged.\n", id, strings.Join(ev.ChangedKinds, ", "))
		fmt.Fprintf(&b, "Section %s (%s:%d-%d):\n", ev.Link.Section, ev.Section.Path, ev.Section.StartLine, ev.Section.EndLine)
		writeIndented(&b, ev.Section.Text)
		fmt.Fprintf(&b, "Current code of %s:\n", ev.Link.Target)
		for _, d := range ev.Symbol.Definitions {
			fmt.Fprintf(&b, "    %s:%d-%d\n", d.Path, d.Range.StartLine, d.Range.EndLine)
		}
		fmt.Fprintf(&b, "If the section still describes the code, run: stumble accept %s --doc-still-accurate", id)
		return b.String()
	}
	return ""
}

func writeIndented(w io.Writer, text string) {
	for _, line := range strings.Split(text, "\n") {
		_, _ = fmt.Fprintf(w, "    | %s\n", line)
	}
}

// skipReason explains why `accept --section` leaves a link alone.
func skipReason(ev *engine.LinkEval) string {
	switch ev.Status {
	case engine.LinkCurrent:
		return "nothing changed since acceptance."
	case engine.LinkUnreviewed:
		return ev.Reason + " Review it and accept it by link ID."
	case engine.LinkStaleCode:
		return "only the code changed; accept it by link ID with --doc-still-accurate."
	case engine.LinkStaleBoth:
		return "the section and the code changed; review it and accept it by link ID."
	default:
		return ev.Reason
	}
}

// resolveSection turns the argument of --section into a full section ID. A
// full ID wins; otherwise the argument is a short form that must match exactly
// one trackable section.
func resolveSection(out *engine.Output, arg string) (string, error) {
	arg = strings.TrimSpace(arg)
	docPath, _, _ := strings.Cut(arg, "#")
	docPath = path.Clean(strings.ReplaceAll(docPath, "\\", "/"))
	doc := out.Documents[docPath]
	if doc == nil {
		return "", fmt.Errorf("section %q: %s is not a scanned document", arg, docPath)
	}
	_, frag, hasFrag := strings.Cut(arg, "#")
	full := docPath
	if hasFrag && frag != "" {
		full += "#" + frag
	}
	if s, err := doc.FindSection(full); err == nil {
		return s.ID, nil
	}
	found := doc.ResolveShort(full)
	switch {
	case len(found) == 0:
		return "", fmt.Errorf("section %q does not exist", arg)
	case len(found) > 1:
		return "", fmt.Errorf("section %q is ambiguous: %s", arg, sectionIDs(found))
	case !found[0].Trackable:
		return "", fmt.Errorf("section %q cannot be identified uniquely", arg)
	}
	return found[0].ID, nil
}

func sectionIDs(ss []*markdown.Section) string {
	ids := make([]string, len(ss))
	for i, s := range ss {
		ids[i] = s.ID
	}
	return strings.Join(ids, ", ")
}
