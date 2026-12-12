package acceptance

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/shutx-net/stumble/internal/baseline"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/testkit"
)

const (
	hashTarget   = "go:example.org/fixture/internal/store:ComputeHash()."
	otherTarget  = "go:example.org/fixture/internal/store:Unrelated()."
	hashSection  = "docs/storage.md#storage/hash-algorithm"
	otherSection = "docs/storage.md#storage/other"
	linksPath    = ".stumble/links.toml"
)

const storageDoc = `# Storage

Intro text.

## Hash Algorithm

The hash uses SHA-256.

### Details

Child text.

## Other

Unrelated text.
`

const hashGo = `package store

func ComputeHash(data []byte) string {
	return "v1"
}

func Unrelated() int {
	return 1
}
`

func tomlLink(id, section, target string, watch ...string) string {
	s := "[[links]]\nid = \"" + id + "\"\nsection = \"" + section + "\"\ntarget = \"" + target + "\"\nrelation = \"describes\"\n"
	if len(watch) > 0 {
		s += "watch = [\"" + strings.Join(watch, "\", \"") + "\"]\n"
	}
	return s + "\n"
}

// trackedRepo is a repository with the link "hash-algo" (watching body and
// signature) from the hash section to ComputeHash.
func trackedRepo(t *testing.T, watch ...string) string {
	t.Helper()
	if len(watch) == 0 {
		watch = []string{"signature", "body"}
	}
	return testkit.NewRepo(t, map[string]string{
		"go.mod":                  "module example.org/fixture\n",
		"internal/store/store.go": hashGo,
		"docs/storage.md":         storageDoc,
		linksPath:                 tomlLink("hash-algo", hashSection, hashTarget, watch...),
	})
}

func mustAccept(t *testing.T, dir string, args ...string) string {
	t.Helper()
	res := testkit.Run(t, dir, append([]string{"accept"}, args...)...)
	if res.Code != 0 {
		t.Fatalf("accept %v: exit %d\n%s%s", args, res.Code, res.Stdout, res.Stderr)
	}
	return res.Stdout
}

// changeDiags returns the diagnostics of the change-tracking rules.
func changeDiags(rep testkit.Report) []diag.Diagnostic {
	var out []diag.Diagnostic
	for _, d := range rep.Diagnostics {
		switch d.Rule {
		case diag.StaleCode, diag.StaleDocument, diag.StaleBoth, diag.UnreviewedLink:
			out = append(out, d)
		}
	}
	return out
}

func ofRule(rep testkit.Report, rule string) []diag.Diagnostic {
	var out []diag.Diagnostic
	for _, d := range rep.Diagnostics {
		if d.Rule == rule {
			out = append(out, d)
		}
	}
	return out
}

func wantNoChange(t *testing.T, dir string) {
	t.Helper()
	rep, _ := testkit.CheckJSON(t, dir)
	if got := changeDiags(rep); len(got) != 0 {
		t.Fatalf("unexpected change diagnostics: %+v", got)
	}
}

func wantOnly(t *testing.T, dir, rule string) diag.Diagnostic {
	t.Helper()
	rep, _ := testkit.CheckJSON(t, dir)
	got := changeDiags(rep)
	if len(got) != 1 || got[0].Rule != rule {
		t.Fatalf("want exactly one %s, got %+v", rule, rep.Diagnostics)
	}
	return got[0]
}

func replaceIn(t *testing.T, dir, rel, from, to string) {
	t.Helper()
	src := testkit.Read(t, dir, rel)
	if !strings.Contains(src, from) {
		t.Fatalf("%s does not contain %q", rel, from)
	}
	testkit.Write(t, dir, rel, strings.Replace(src, from, to, 1))
}

func TestAC09_UnreviewedLink(t *testing.T) {
	dir := trackedRepo(t)
	d := wantOnly(t, dir, diag.UnreviewedLink)
	if d.Link != "hash-algo" || d.Severity != diag.Notice || d.Message != "Link has no accepted state." {
		t.Errorf("diagnostic = %+v", d)
	}
	res := testkit.Run(t, dir, "check")
	if !strings.Contains(res.Stdout, "NOTICE  UNREVIEWED_LINK   hash-algo\n") {
		t.Errorf("text output:\n%s", res.Stdout)
	}
	if testkit.Exists(dir, baseline.Path) {
		t.Error("check wrote baseline.lock")
	}
}

func TestAC10_BodyChangeStaleCode(t *testing.T) {
	dir := trackedRepo(t)
	mustAccept(t, dir, "hash-algo")
	wantNoChange(t, dir)
	replaceIn(t, dir, "internal/store/store.go", `"v1"`, `"v2"`)
	d := wantOnly(t, dir, diag.StaleCode)
	if d.Link != "hash-algo" || !slices.Equal(d.Changed, []string{"body"}) || d.Severity != diag.Warning {
		t.Errorf("diagnostic = %+v", d)
	}
	if d.Target == nil || d.Target.ID != hashTarget || d.Target.Path != "internal/store/store.go" || d.Target.Line != 3 {
		t.Errorf("target = %+v", d.Target)
	}
	res := testkit.Run(t, dir, "check")
	for _, want := range []string{
		"WARN    STALE_CODE        hash-algo\n",
		"        ComputeHash: body fingerprint changed since acceptance.\n",
		"        Section: " + hashSection + "\n",
		"        Target: internal/store/store.go:3\n",
	} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("text output lacks %q:\n%s", want, res.Stdout)
		}
	}
}

func TestAC11_BodyOnlySignatureWatch(t *testing.T) {
	dir := trackedRepo(t, "signature")
	mustAccept(t, dir, "hash-algo")
	replaceIn(t, dir, "internal/store/store.go", `"v1"`, `"v2"`)
	wantNoChange(t, dir)
	// Control: a signature change is reported.
	replaceIn(t, dir, "internal/store/store.go", "data []byte)", "data []byte, salt string)")
	d := wantOnly(t, dir, diag.StaleCode)
	if !slices.Equal(d.Changed, []string{"signature"}) {
		t.Errorf("changed = %v", d.Changed)
	}
}

func TestAC12_UnrelatedChanges(t *testing.T) {
	dir := trackedRepo(t)
	mustAccept(t, dir, "hash-algo")
	replaceIn(t, dir, "internal/store/store.go", "return 1", "return 2")
	replaceIn(t, dir, "docs/storage.md", "Unrelated text.", "Other unrelated text.")
	replaceIn(t, dir, "docs/storage.md", "Intro text.", "New intro text.")
	wantNoChange(t, dir)
}

func TestAC13_ChildSectionOnly(t *testing.T) {
	dir := trackedRepo(t)
	mustAccept(t, dir, "hash-algo")
	replaceIn(t, dir, "docs/storage.md", "Child text.", "Changed child text.")
	wantNoChange(t, dir)
	// Control: the section's own text is tracked.
	replaceIn(t, dir, "docs/storage.md", "The hash uses SHA-256.", "The hash uses BLAKE3.")
	wantOnly(t, dir, diag.StaleDocument)
}

func TestAC15_DocumentOnly(t *testing.T) {
	dir := trackedRepo(t)
	mustAccept(t, dir, "hash-algo")
	replaceIn(t, dir, "docs/storage.md", "The hash uses SHA-256.", "The hash uses BLAKE3.")
	d := wantOnly(t, dir, diag.StaleDocument)
	if d.Link != "hash-algo" || !slices.Equal(d.Links, []string{"hash-algo"}) || d.Document == nil || d.Document.Section != hashSection {
		t.Errorf("diagnostic = %+v", d)
	}
	// Whitespace-only edits of the section are not changes.
	dir = trackedRepo(t)
	mustAccept(t, dir, "hash-algo")
	replaceIn(t, dir, "docs/storage.md", "The hash uses SHA-256.", "The hash uses SHA-256.  \n\n\n")
	wantNoChange(t, dir)
}

func TestAC16_BothChanged(t *testing.T) {
	dir := trackedRepo(t)
	mustAccept(t, dir, "hash-algo")
	replaceIn(t, dir, "docs/storage.md", "The hash uses SHA-256.", "The hash uses BLAKE3.")
	replaceIn(t, dir, "internal/store/store.go", `"v1"`, `"v2"`)
	before := treeHash(t, dir)
	d := wantOnly(t, dir, diag.StaleBoth)
	if d.Link != "hash-algo" || !slices.Equal(d.Changed, []string{"body"}) {
		t.Errorf("diagnostic = %+v", d)
	}
	if treeHash(t, dir) != before {
		t.Error("check changed a file")
	}
	// Still stale on the next run: nothing was accepted implicitly.
	wantOnly(t, dir, diag.StaleBoth)
}

func TestAC17_CodeOnlyNeedsFlag(t *testing.T) {
	dir := trackedRepo(t)
	mustAccept(t, dir, "hash-algo")
	replaceIn(t, dir, "internal/store/store.go", `"v1"`, `"v2"`)
	before := lockBytes(t, dir)
	res := testkit.Run(t, dir, "accept", "hash-algo")
	if res.Code != 1 || res.Stdout != "" {
		t.Fatalf("exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	for _, want := range []string{"The hash uses SHA-256.", "internal/store/store.go:3-5", "--doc-still-accurate", "Section " + hashSection} {
		if !strings.Contains(res.Stderr, want) {
			t.Errorf("refusal lacks %q:\n%s", want, res.Stderr)
		}
	}
	if lockBytes(t, dir) != before {
		t.Error("a refused accept changed baseline.lock")
	}
	wantOnly(t, dir, diag.StaleCode)
	out := mustAccept(t, dir, "hash-algo", "--doc-still-accurate")
	if out != "Accepted hash-algo\n" {
		t.Errorf("output = %q", out)
	}
	wantNoChange(t, dir)
}

func TestAC18_AcceptClearsStale(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"go.mod":                  "module example.org/fixture\n",
		"internal/store/store.go": hashGo,
		"docs/storage.md":         storageDoc,
		linksPath:                 tomlLink("hash-algo", hashSection, hashTarget, "body") + tomlLink("other", otherSection, otherTarget, "body"),
	})
	mustAccept(t, dir, "hash-algo", "other")
	replaceIn(t, dir, "internal/store/store.go", `"v1"`, `"v2"`)
	replaceIn(t, dir, "internal/store/store.go", "return 1", "return 2")
	rep, _ := testkit.CheckJSON(t, dir)
	if got := ofRule(rep, diag.StaleCode); len(got) != 2 {
		t.Fatalf("diagnostics = %+v", rep.Diagnostics)
	}
	mustAccept(t, dir, "hash-algo", "--doc-still-accurate")
	rep, _ = testkit.CheckJSON(t, dir)
	got := changeDiags(rep)
	if len(got) != 1 || got[0].Rule != diag.StaleCode || got[0].Link != "other" {
		t.Fatalf("after accept: %+v", rep.Diagnostics)
	}
}

func TestAC20_DuplicateHeading(t *testing.T) {
	dir := trackedRepo(t)
	mustAccept(t, dir, "hash-algo")
	before := lockBytes(t, dir)
	replaceIn(t, dir, "docs/storage.md", "## Other\n", "## Hash Algorithm\n\nA second section with the same name.\n\n## Other\n")
	rep, code := testkit.CheckJSON(t, dir)
	got := ofRule(rep, diag.BrokenReference)
	if len(got) != 1 || got[0].Link != "hash-algo" || got[0].Message != "Section `"+hashSection+"` is not unique." {
		t.Fatalf("diagnostics = %+v", rep.Diagnostics)
	}
	if code != 1 || len(changeDiags(rep)) != 0 {
		t.Errorf("exit %d, change diagnostics %+v", code, changeDiags(rep))
	}
	res := testkit.Run(t, dir, "accept", "hash-algo")
	if res.Code != 1 || !strings.Contains(res.Stderr, "is not unique") || lockBytes(t, dir) != before {
		t.Errorf("accept: exit %d\n%s", res.Code, res.Stderr)
	}
}

func TestAC14_EndToEnd(t *testing.T) {
	dir := trackedRepo(t)
	mustAccept(t, dir, "hash-algo")
	testkit.Write(t, dir, "internal/store/store.go", `package store

// ComputeHash hashes data.
func   ComputeHash( data []byte )   string {

	// the version
	return   "v1" // trailing
}

func Unrelated() int { return 1 }
`)
	wantNoChange(t, dir)
}

func TestAC21_UnsupportedTargetLanguage(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"docs/storage.md": storageDoc,
		linksPath:         tomlLink("ada-link", hashSection, "ada:pkg:Proc()."),
	})
	rep, code := testkit.CheckJSON(t, dir)
	got := ofRule(rep, diag.AnalysisIncomplete)
	if len(got) != 1 || got[0].Link != "ada-link" || !strings.Contains(got[0].Message, "no analyzer serves ada code") {
		t.Fatalf("diagnostics = %+v", rep.Diagnostics)
	}
	if code != 0 || len(ofRule(rep, diag.BrokenReference)) != 0 || len(changeDiags(rep)) != 0 {
		t.Errorf("exit %d, %+v", code, rep.Diagnostics)
	}
	res := testkit.Run(t, dir, "accept", "ada-link")
	if res.Code != 1 || testkit.Exists(dir, baseline.Path) {
		t.Errorf("accept: exit %d, lock written %v\n%s", res.Code, testkit.Exists(dir, baseline.Path), res.Stderr)
	}
}

// git runs git in dir without the user's configuration.
func git(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	full := append([]string{
		"-c", "user.name=stumble-test", "-c", "user.email=test@example.invalid",
		"-c", "core.autocrlf=false", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false",
	}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(t, dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

// AC-24: two branches that accept the same link separately conflict in
// baseline.lock when they are merged.
func TestAC24_MergeConflict(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	dir := trackedRepo(t)
	mustAccept(t, dir, "hash-algo")
	mustGit(t, dir, "init")
	mustGit(t, dir, "add", "-A")
	mustGit(t, dir, "commit", "-m", "base")

	mustGit(t, dir, "checkout", "-b", "docs-branch")
	replaceIn(t, dir, "docs/storage.md", "The hash uses SHA-256.", "The hash uses BLAKE3.")
	mustAccept(t, dir, "hash-algo")
	mustGit(t, dir, "commit", "-am", "accept the section change")

	mustGit(t, dir, "checkout", "main")
	mustGit(t, dir, "checkout", "-b", "code-branch")
	replaceIn(t, dir, "internal/store/store.go", `"v1"`, `"v2"`)
	mustAccept(t, dir, "hash-algo", "--doc-still-accurate")
	mustGit(t, dir, "commit", "-am", "accept the code change")

	mustGit(t, dir, "checkout", "docs-branch")
	if out, err := git(t, dir, "merge", "--no-edit", "code-branch"); err == nil {
		t.Fatalf("the merge did not conflict:\n%s", out)
	}
	conflicted := strings.Fields(mustGit(t, dir, "diff", "--name-only", "--diff-filter=U"))
	if !slices.Equal(conflicted, []string{baseline.Path}) {
		t.Errorf("conflicted files = %v, want only %s", conflicted, baseline.Path)
	}
}

func TestWorkItem7_DefinitionEdit(t *testing.T) {
	for name, edit := range map[string][2]string{
		"watch":   {`watch = ["signature", "body"]`, `watch = ["body"]`},
		"target":  {hashTarget, otherTarget},
		"section": {hashSection, otherSection},
	} {
		t.Run(name, func(t *testing.T) {
			dir := trackedRepo(t)
			mustAccept(t, dir, "hash-algo")
			replaceIn(t, dir, linksPath, edit[0], edit[1])
			d := wantOnly(t, dir, diag.UnreviewedLink)
			if d.Message != "Link definition changed since acceptance." {
				t.Errorf("message = %q", d.Message)
			}
			// Reviewing the new definition accepts it.
			mustAccept(t, dir, "hash-algo")
			wantNoChange(t, dir)
		})
	}
}

func TestWorkItem7_AcceptRefused(t *testing.T) {
	cases := map[string]struct {
		files   map[string]string
		message string
	}{
		"missing section": {
			files:   map[string]string{linksPath: tomlLink("l", "docs/storage.md#storage/nope", hashTarget)},
			message: "Section `docs/storage.md#storage/nope` does not exist.",
		},
		"missing document": {
			files:   map[string]string{linksPath: tomlLink("l", "docs/none.md#x", hashTarget)},
			message: "Section `docs/none.md#x` does not exist.",
		},
		"missing target": {
			files:   map[string]string{linksPath: tomlLink("l", hashSection, "go:example.org/fixture/internal/store:Gone().")},
			message: "Target `go:example.org/fixture/internal/store:Gone().` does not exist.",
		},
		"short section form": {
			files:   map[string]string{linksPath: tomlLink("l", "docs/storage.md#hash-algorithm", hashTarget)},
			message: "Section `docs/storage.md#hash-algorithm` does not exist.",
		},
		"incomplete analysis": {
			files: map[string]string{
				linksPath:                  tomlLink("l", hashSection, hashTarget),
				"internal/store/broken.go": "package store\n\nfunc Broken( {\n",
			},
		},
		"broken link in the section": {
			files: map[string]string{
				"docs/storage.md": strings.Replace(storageDoc, "The hash uses SHA-256.", "The hash uses [SHA-256](missing.md).", 1),
				linksPath:         tomlLink("l", hashSection, hashTarget),
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{
				"go.mod":                  "module example.org/fixture\n",
				"internal/store/store.go": hashGo,
				"docs/storage.md":         storageDoc,
			}
			for k, v := range tc.files {
				files[k] = v
			}
			dir := testkit.NewRepo(t, files)
			rep, _ := testkit.CheckJSON(t, dir)
			if tc.message != "" {
				got := ofRule(rep, diag.BrokenReference)
				if len(got) != 1 || got[0].Link != "l" || got[0].Message != tc.message {
					t.Fatalf("diagnostics = %+v", rep.Diagnostics)
				}
			}
			res := testkit.Run(t, dir, "accept", "l")
			if res.Code != 1 || res.Stdout != "" || !strings.Contains(res.Stderr, "Refused l:") {
				t.Errorf("accept: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
			}
			if testkit.Exists(dir, baseline.Path) {
				t.Error("a refused accept wrote baseline.lock")
			}
		})
	}
}

func TestWorkItem7_NoAcceptAll(t *testing.T) {
	dir := trackedRepo(t)
	for _, args := range [][]string{
		{"accept"},
		{"accept", "--all"},
		{"accept", "*"},
		{"accept", ""},
		{"accept", "--section"},
		{"accept", "--section", ""},
		{"accept", "--section", "hash-algo", "hash-algo"},
		{"accept", "--section", hashSection, "--doc-still-accurate"},
		{"accept", "--doc-still-accurate"},
		{"accept", "nope"},
	} {
		res := testkit.Run(t, dir, args...)
		if res.Code != 2 || res.Stdout != "" {
			t.Errorf("accept %q: exit %d\n%s%s", args, res.Code, res.Stdout, res.Stderr)
		}
	}
	if testkit.Exists(dir, baseline.Path) {
		t.Error("a rejected accept wrote baseline.lock")
	}
}

func TestWorkItem7_GroupedSectionAccept(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"go.mod":                  "module example.org/fixture\n",
		"internal/store/store.go": hashGo,
		"docs/storage.md":         storageDoc,
		linksPath: tomlLink("a-hash", hashSection, hashTarget) + tomlLink("b-unrelated", hashSection, otherTarget) +
			tomlLink("c-body", hashSection, hashTarget, "body") + tomlLink("d-other", otherSection, otherTarget),
	})
	mustAccept(t, dir, "a-hash", "b-unrelated", "c-body", "d-other")
	replaceIn(t, dir, "docs/storage.md", "The hash uses SHA-256.", "The hash uses BLAKE3.")
	replaceIn(t, dir, "internal/store/store.go", `"v1"`, `"v2"`)

	rep, _ := testkit.CheckJSON(t, dir)
	docs := ofRule(rep, diag.StaleDocument)
	if len(docs) != 1 || !slices.Equal(docs[0].Links, []string{"a-hash", "b-unrelated"}) || docs[0].Link != "" {
		t.Fatalf("grouped diagnostics = %+v", rep.Diagnostics)
	}
	if both := ofRule(rep, diag.StaleBoth); len(both) != 1 || both[0].Link != "c-body" {
		t.Fatalf("diagnostics = %+v", rep.Diagnostics)
	}
	res := testkit.Run(t, dir, "check")
	if !strings.Contains(res.Stdout, "WARN    STALE_DOCUMENT    "+hashSection+"\n") || !strings.Contains(res.Stdout, "Links: a-hash, b-unrelated") {
		t.Errorf("text output:\n%s", res.Stdout)
	}

	// The short form resolves to the section; the other links are skipped.
	res = testkit.Run(t, dir, "accept", "--section", "docs/storage.md#hash-algorithm")
	if res.Code != 0 {
		t.Fatalf("exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	for _, want := range []string{"Accepted a-hash\n", "Accepted b-unrelated\n", "Skipped c-body: "} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, res.Stdout)
		}
	}
	rep, _ = testkit.CheckJSON(t, dir)
	if len(ofRule(rep, diag.StaleDocument)) != 0 {
		t.Errorf("STALE_DOCUMENT remains: %+v", rep.Diagnostics)
	}
	if both := ofRule(rep, diag.StaleBoth); len(both) != 1 || both[0].Link != "c-body" {
		t.Errorf("c-body must stay stale: %+v", rep.Diagnostics)
	}
	// Nothing left to accept by section: exit 1, nothing written.
	before := lockBytes(t, dir)
	res = testkit.Run(t, dir, "accept", "--section", hashSection)
	if res.Code != 1 || lockBytes(t, dir) != before {
		t.Errorf("second accept --section: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	// An unknown or ambiguous section is a usage error.
	for _, arg := range []string{"docs/storage.md#nope", "docs/other.md#x", "docs/storage.md#details/x"} {
		if res := testkit.Run(t, dir, "accept", "--section", arg); res.Code != 2 {
			t.Errorf("accept --section %s: exit %d\n%s", arg, res.Code, res.Stderr)
		}
	}
}

func TestWorkItem7_AcceptAllOrNothing(t *testing.T) {
	dir := trackedRepo(t)
	res := testkit.Run(t, dir, "accept", "hash-algo")
	if res.Code != 0 {
		t.Fatal(res.Stderr)
	}
	good := lockBytes(t, dir)
	// A second link that cannot be accepted must keep the first from being written.
	testkit.Write(t, dir, linksPath, testkit.Read(t, dir, linksPath)+
		tomlLink("other", otherSection, otherTarget)+tomlLink("gone", otherSection, "go:example.org/fixture/internal/store:Gone()."))
	replaceIn(t, dir, "docs/storage.md", "The hash uses SHA-256.", "The hash uses BLAKE3.")
	res = testkit.Run(t, dir, "accept", "hash-algo", "other", "gone")
	if res.Code != 1 || lockBytes(t, dir) != good {
		t.Errorf("exit %d, lock changed %v\n%s", res.Code, lockBytes(t, dir) != good, res.Stderr)
	}
}

func TestWorkItem7_LockLayout(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"go.mod":                  "module example.org/fixture\n",
		"internal/store/store.go": hashGo,
		"docs/storage.md":         storageDoc + "\nSee `store.ComputeHash`.\n",
		linksPath:                 tomlLink("z-sig", hashSection, hashTarget) + tomlLink("a-both", otherSection, otherTarget, "body", "signature"),
	})
	mustRecord(t, dir)
	mustAccept(t, dir, "z-sig", "a-both")
	lock := lockBytes(t, dir)
	i := strings.Index(lock, "[[accepted]]")
	if i < 0 || !strings.Contains(lock[:i], "[[references]]") {
		t.Fatalf("lock:\n%s", lock)
	}
	blocks := strings.Split(strings.TrimSpace(lock[i:]), "\n\n")
	if len(blocks) != 2 {
		t.Fatalf("accepted blocks = %q", blocks)
	}
	keys := func(block string) []string {
		var ks []string
		for _, line := range strings.Split(block, "\n")[1:] {
			k, _, _ := strings.Cut(line, " = ")
			ks = append(ks, k)
		}
		return ks
	}
	if !strings.Contains(blocks[0], `link = "a-both"`) || !slices.Equal(keys(blocks[0]), []string{"link", "state", "section_digest", "signature_digest", "body_digest"}) {
		t.Errorf("first block:\n%s", blocks[0])
	}
	if !strings.Contains(blocks[1], `link = "z-sig"`) || !slices.Equal(keys(blocks[1]), []string{"link", "state", "section_digest", "signature_digest"}) {
		t.Errorf("second block:\n%s", blocks[1])
	}
	// Accepting again changes nothing, and the references are untouched.
	out := mustAccept(t, dir, "z-sig")
	if out != "z-sig: already accepted\n" || lockBytes(t, dir) != lock {
		t.Errorf("output %q, lock changed %v", out, lockBytes(t, dir) != lock)
	}
}

func TestWorkItem7_AcceptDropsUnknownLinks(t *testing.T) {
	dir := trackedRepo(t)
	mustAccept(t, dir, "hash-algo")
	testkit.Write(t, dir, linksPath, testkit.Read(t, dir, linksPath)+tomlLink("extra", otherSection, otherTarget))
	mustAccept(t, dir, "extra")
	if !strings.Contains(lockBytes(t, dir), `link = "extra"`) {
		t.Fatal("extra was not accepted")
	}
	testkit.Write(t, dir, linksPath, tomlLink("hash-algo", hashSection, hashTarget, "signature", "body")+tomlLink("new", otherSection, otherTarget))
	mustAccept(t, dir, "new")
	lock := lockBytes(t, dir)
	if strings.Contains(lock, `link = "extra"`) || !strings.Contains(lock, `link = "hash-algo"`) || !strings.Contains(lock, `link = "new"`) {
		t.Errorf("lock:\n%s", lock)
	}
	wantNoChange(t, dir)
}

func TestWorkItem7_SchemaMismatch(t *testing.T) {
	dir := trackedRepo(t)
	mustAccept(t, dir, "hash-algo")
	replaceIn(t, dir, baseline.Path, "fingerprint_schema = 1", "fingerprint_schema = 2")
	replaceIn(t, dir, "internal/store/store.go", `"v1"`, `"v2"`)
	rep, _ := testkit.CheckJSON(t, dir)
	got := ofRule(rep, diag.AnalysisIncomplete)
	if len(got) != 1 || !strings.Contains(got[0].Message, "fingerprint schema 2") || len(changeDiags(rep)) != 0 {
		t.Fatalf("diagnostics = %+v", rep.Diagnostics)
	}
	before := lockBytes(t, dir)
	res := testkit.Run(t, dir, "accept", "hash-algo", "--doc-still-accurate")
	if res.Code != 1 || lockBytes(t, dir) != before {
		t.Errorf("accept: exit %d\n%s", res.Code, res.Stderr)
	}
}

func TestWorkItem7_NonexistentSection(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"go.mod":                  "module example.org/fixture\n",
		"internal/store/store.go": hashGo,
		"docs/storage.md":         storageDoc,
		linksPath:                 tomlLink("l", "docs/storage.md#storage/missing", hashTarget),
	})
	rep, code := testkit.CheckJSON(t, dir)
	got := ofRule(rep, diag.BrokenReference)
	if code != 1 || len(got) != 1 || got[0].Message != "Section `docs/storage.md#storage/missing` does not exist." || got[0].Link != "l" {
		t.Fatalf("exit %d, %+v", code, rep.Diagnostics)
	}
}

func TestWorkItem7_LinksFileErrors(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"unknown key":      {"[[links]]\nid = \"a\"\nbogus = 1\n", "unknown key"},
		"bad relation":     {strings.Replace(tomlLink("a", hashSection, hashTarget), "describes", "tests", 1), `link "a": relation must be "describes"`},
		"path target":      {tomlLink("a", hashSection, "internal/store/store.go"), `link "a": target "internal/store/store.go" is not a symbol ID`},
		"empty watch":      {strings.Replace(tomlLink("a", hashSection, hashTarget), "describes\"\n", "describes\"\nwatch = []\n", 1), `link "a": watch must not be empty`},
		"unknown watch":    {tomlLink("a", hashSection, hashTarget, "deps"), `unknown watch value "deps"`},
		"duplicate id":     {tomlLink("a", hashSection, hashTarget) + tomlLink("a", otherSection, otherTarget), `link "a": duplicate id`},
		"bad id":           {tomlLink("-a", hashSection, hashTarget), `link "-a": id must match`},
		"missing id":       {"[[links]]\nsection = \"x\"\n", "link 1: id is required"},
		"missing section":  {"[[links]]\nid = \"a\"\ntarget = \"" + hashTarget + "\"\nrelation = \"describes\"\n", `link "a": section is required`},
		"invalid toml":     {"[[links]\n", "links.toml"},
		"missing relation": {"[[links]]\nid = \"a\"\nsection = \"x\"\ntarget = \"" + hashTarget + "\"\n", `relation must be "describes"`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := testkit.NewRepo(t, map[string]string{linksPath: tc.body, "docs/storage.md": storageDoc})
			for _, args := range [][]string{{"check"}, {"accept", "a"}} {
				res := testkit.Run(t, dir, args...)
				if res.Code != 2 || !strings.Contains(res.Stderr, ".stumble/links.toml") || !strings.Contains(res.Stderr, tc.want) {
					t.Errorf("%v: exit %d\n%s", args, res.Code, res.Stderr)
				}
			}
		})
	}
}

func TestWorkItem7_SeverityOffStillBlocksAccept(t *testing.T) {
	dir := trackedRepo(t)
	testkit.Write(t, dir, config.Path, "version = 1\n[checks]\nbroken_reference = \"off\"\nunreviewed_link = \"off\"\n")
	rep, _ := testkit.CheckJSON(t, dir)
	if len(rep.Diagnostics) != 0 {
		t.Fatalf("diagnostics = %+v", rep.Diagnostics)
	}
	testkit.Write(t, dir, linksPath, tomlLink("l", "docs/storage.md#storage/nope", hashTarget))
	if res := testkit.Run(t, dir, "accept", "l"); res.Code != 1 {
		t.Errorf("accept of a broken link with the rule off: exit %d\n%s", res.Code, res.Stderr)
	}
}
