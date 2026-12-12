package cli

import (
	"flag"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/shutx-net/stumble/internal/baseline"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/engine"
	"github.com/shutx-net/stumble/internal/reference"
)

const recordUsage = "stumble record\n       stumble record --update <document>..."

// runRecord records the uniquely resolved inferred references in
// .stumble/baseline.lock, or retargets the records of the given documents.
func runRecord(env Env, root string, args []string) int {
	flags := flag.NewFlagSet("record", flag.ContinueOnError)
	update := flags.Bool("update", false, "retarget the records of the given documents whose target moved")
	pos, code, done := parseFlags(env, flags, recordUsage, args)
	if done {
		return code
	}
	if !*update && len(pos) > 0 {
		return usageError(env, recordUsage, "record takes no arguments (use --update <document>...)")
	}
	if *update && len(pos) == 0 {
		return usageError(env, recordUsage, "--update needs at least one document")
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
	if *update {
		return recordUpdate(env, root, out, pos)
	}
	return recordAll(env, root, out)
}

func recordAll(env Env, root string, out *engine.Output) int {
	lock := *out.Lock
	lock.References = nil
	var removed, broken int
	have := map[baseline.Key]bool{}
	for _, st := range out.Records {
		if !st.Appears {
			removed++
			continue
		}
		lock.References = append(lock.References, st.Record)
		have[baseline.Key{Document: st.Record.Document, Text: st.Record.Text}] = true
		if st.Gone {
			broken++
		}
	}
	kept := len(lock.References)
	added := 0
	for _, r := range out.References.All {
		if r.State != reference.StateResolved {
			continue
		}
		t := r.Targets[0]
		rec := baseline.Reference{Document: r.Document, Kind: baseline.KindPath, Target: t.Path}
		if t.ID != "" {
			rec.Kind, rec.Target = baseline.KindSymbol, t.ID
		}
		for _, text := range r.Unrecorded {
			key := baseline.Key{Document: r.Document, Text: text}
			// Text that TOML cannot hold is left unrecorded.
			if have[key] || !utf8.ValidString(text) {
				continue
			}
			have[key] = true
			rec.Text = text
			lock.References = append(lock.References, rec)
			added++
		}
	}
	if added > 0 || removed > 0 {
		if err := baseline.Write(root, &lock); err != nil {
			return fail(env, "%v", err)
		}
	}
	_, _ = fmt.Fprintf(env.Stdout, "Recorded %d new references, removed %d, kept %d (%d broken).\n", added, removed, kept, broken)
	return 0
}

func recordUpdate(env Env, root string, out *engine.Output, docs []string) int {
	want := map[string]bool{}
	for _, arg := range docs {
		rel, err := repoPath(env.Dir, root, arg)
		if err != nil {
			return fail(env, "%v", err)
		}
		if out.Documents[rel] == nil {
			return fail(env, "%s is not a scanned document", arg)
		}
		want[rel] = true
	}
	lock := *out.Lock
	lock.References = slices.Clone(out.Lock.References)
	var changes []string
	for i, st := range out.Records {
		if !want[st.Record.Document] || !st.Appears || !st.Gone || st.Candidate == nil {
			continue
		}
		next := st.Candidate.Path
		if st.Candidate.ID != "" {
			next = st.Candidate.ID
		}
		lock.References[i].Target = next
		changes = append(changes, fmt.Sprintf("%s: %s: %s -> %s", st.Record.Document, st.Record.Text, st.Record.Target, next))
	}
	if len(changes) == 0 {
		_, _ = fmt.Fprintln(env.Stdout, "No records to update.")
		return 0
	}
	if err := baseline.Write(root, &lock); err != nil {
		return fail(env, "%v", err)
	}
	_, _ = fmt.Fprintln(env.Stdout, strings.Join(changes, "\n"))
	return 0
}

// repoPath converts a document argument, relative to the working directory or
// absolute, to a repository path.
func repoPath(dir, root, arg string) (string, error) {
	p := arg
	if !filepath.IsAbs(p) {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", err
		}
		p = filepath.Join(abs, p)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absRoot, p)
	if err != nil {
		return "", err
	}
	rel = path.Clean(filepath.ToSlash(rel))
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("%s is outside the repository", arg)
	}
	return rel, nil
}
