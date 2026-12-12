# Stumble

Stumble keeps Markdown documentation and the code it describes from drifting apart. It runs two checks, both deterministic and fully offline (no network access, no LLM, no cache):

1. **Reference integrity.** Links and inline-code references in Markdown (`docs/guide.md`, `` `store.ComputeHash` ``, `` `internal/store/hash.go` ``) must still point at something that exists.
2. **Change tracking.** You declare that a documentation section *describes* a piece of code. When the code or the section changes after you last reviewed the pair, Stumble reports it until someone reviews and accepts the new state.

Stumble never rewrites your documents and never decides on its own that a change is fine: `check`, `status`, `context` and `discover` write nothing, and `accept` refuses to approve a code change unless the document changed too or you confirm explicitly.

## Status

Phase 1. Only Go code is analyzed (syntactically, using the Go standard library parser; no `go` command is run). Other languages are not analyzed, and links to them are reported as `ANALYSIS_INCOMPLETE`, never as errors. Differential checks (`check --base`), `migrate` and `adopt` belong to Phase 2 and do not exist yet.

## Install

```sh
go install github.com/shutx-net/stumble/cmd/stumble@latest
```

Go 1.27 is required to build it. The repository ships a Nix flake dev shell (`nix develop`) with the matching toolchain.

## Quick start

Run all commands from the repository root (or any directory below the nearest `.stumble/`).

### 1. Create the configuration and see where you stand

```sh
stumble init      # writes .stumble/config.toml only
stumble check
```

Initially only `BROKEN_REFERENCE` fails the run. If there are many findings, lower severities in `[checks]` of `.stumble/config.toml` (for example `broken_reference = "warning"`). `stumble status` summarizes counts, and `stumble discover` lists every inline reference with its resolution state.

### 2. Silence false positives

Three tools, from narrow to wide:

- A comment `<!-- stumble-ignore -->` suppresses the references in the next block; `<!-- stumble-ignore-file -->` suppresses the rest of the file.
- `[[ignore]]` in `config.toml` suppresses one reference text in one document (globs allowed for `document`).
- `[[overrides]]` with `inline_references = "off"` stops extracting inline-code references in documents such as `CHANGELOG.md` or `docs/adr/**`. Markdown links are still checked. References already recorded for such a document are kept, not judged, so changing the configuration cannot clear a `BROKEN_REFERENCE`.

Suppressed references are counted in the summary, never silently dropped.

### 3. Record inferred references

```sh
stumble record
```

`record` stores every inline reference that resolves uniquely in `.stumble/baseline.lock`. From then on, a recorded reference whose target disappears is a `BROKEN_REFERENCE` (an error), instead of a quiet `UNRESOLVED_REFERENCE`. Run it again after you add documentation; it also drops records whose text no longer appears. Use `stumble record --update docs/storage.md` to re-point the records of a document when a recorded target moved and the same text now resolves uniquely elsewhere (for example after a package move). A record whose target is gone is kept, and reported as broken, until you do that.

### 4. Link sections to code and accept them

Write `.stumble/links.toml`:

```toml
[[links]]
id = "storage-hash-algorithm"
section = "docs/storage.md#content-addressable-storage/hash-algorithm"
target = "go:example.org/app/internal/storage:ComputeHash()."
relation = "describes"
watch = ["signature", "body"]   # optional; default is ["signature"]
```

`stumble discover` shows candidate relations and the exact symbol IDs. A link with no accepted state is reported as `UNREVIEWED_LINK`. After reviewing the section and the code, accept it:

```sh
stumble accept storage-hash-algorithm
```

Later, when the watched code changes (`STALE_CODE`), when the section text changes (`STALE_DOCUMENT`), or both (`STALE_BOTH`), `check` reports it. Update the documentation, then accept again. If only the code changed and the document is still correct, say so explicitly:

```sh
stumble accept storage-hash-algorithm --doc-still-accurate
```

`stumble accept --section 'docs/storage.md#hash-algorithm'` accepts the links of one section whose only change is the section text (`STALE_DOCUMENT`); it skips the others with a reason.

`accept` refuses while the link, or any reference in its section, is broken or incompletely analyzed. Severity settings do not change this: turning a rule `off` hides the diagnostic but does not make a broken state acceptable.

### 5. Tighten gradually

Once the amount of output is manageable, raise severities (`stale_code = "error"`) or set `fail_on = "warning"` under `[policy]`, and commit `.stumble/` including `baseline.lock`.

## Commands

| Command | Purpose |
|---|---|
| `stumble init` | Create `.stumble/config.toml`. Refuses to overwrite an existing one. |
| `stumble analyzers list` | List analyzers, modes and capabilities. |
| `stumble discover` | Show inline references, their resolution state and candidate relations. Writes nothing. |
| `stumble record [--update <document>...]` | Record uniquely resolved references in `baseline.lock`. |
| `stumble check [--format text\|json]` | Run both checks. Writes nothing. |
| `stumble status` | Counts of unrecorded, unresolved and unreviewed items and of files no analyzer covers. Always exits 0 on success. |
| `stumble context <path-or-symbol-id>... [--format text\|json]` | Documentation sections and diagnostics related to a file or symbol. Useful before editing code. |
| `stumble accept <link-id>... [--doc-still-accurate]`<br>`stumble accept --section <section-id>` | Accept the current state of links (after review). |

## Configuration files

All files live in `.stumble/`. Stumble reads the nearest `.stumble/` in the working directory or any parent as the repository root.

| File | Written by | Purpose |
|---|---|---|
| `config.toml` | you (`init` creates it) | `version = 1`; `[scan]` `documents` and `exclude` globs; `[analyzers.go]` `mode`, `required`; `[checks]` severity per rule (`error`, `warning`, `notice`, `off`); `[[overrides]]`; `[[ignore]]`; `[policy] fail_on`. Unknown keys are errors. The generated file documents every key. |
| `links.toml` | you | The `describes` links between sections and code symbols. |
| `baseline.lock` | `record` and `accept` | Recorded references and accepted states. Tool-managed: do not edit by hand. Review its diffs in pull requests, because a change to it is a statement that someone reviewed documentation against code. Its format is deterministic, so two branches that accept the same link conflict on merge, which is intended. |

Stumble does not read `.gitignore`. By default it excludes hidden directories, `vendor`, `node_modules`, `generated` and `testdata`. If tools leave untracked copies of the repository or generated Markdown in your tree, add them to `[scan] exclude`.

## What counts as an inline reference

Stumble looks at inline code spans (`` `like this` ``) and Markdown links.

- Paths (`internal/store/hash.go`, `docs/setup.md`) and file names (`hash.go`) are checked against the repository. `record` records path forms too.
- Qualified names (`store.ComputeHash`, `Store.Put`) and call forms (`ComputeHash()`) are resolved against the symbol index.
- Plain lowercase words, prose such as `and/or` or `application/json`, and `...` patterns (`./...`, `Printf(format, args...)`) are ignored.
- Bare identifiers (`ComputeHash`, `Mystery`) are only reported when they resolve uniquely. Otherwise they are only counted in the summary as "unreported bare identifiers", because a single word in code font is too often not a reference.
- URLs, links leaving the repository, and excluded paths are skipped and counted.

## Diagnostics

| Rule | Default | Meaning |
|---|---|---|
| `BROKEN_REFERENCE` | error | A Markdown link target does not exist, or a recorded reference no longer resolves. |
| `UNRESOLVED_REFERENCE` | notice | An inline reference resolves to nothing. |
| `AMBIGUOUS_REFERENCE` | notice | An inline reference matches several symbols (candidates are listed). |
| `UNRECORDED_REFERENCE` | notice | A reference resolves but is not recorded yet (`stumble record`). |
| `STALE_CODE` | warning | The watched code changed since acceptance; the section did not. |
| `STALE_DOCUMENT` | warning | The section changed since acceptance; the code did not. |
| `STALE_BOTH` | warning | Both changed. Nothing is accepted implicitly. |
| `UNREVIEWED_LINK` | notice | A link has no accepted state. |
| `ANALYSIS_INCOMPLETE` | warning | An analyzer failed or is missing, or no analyzer serves the target's language; the affected checks were not done. |

Formatting-only changes to code (whitespace, comments, formatting) and whitespace-only changes to a section do not count as changes. Changes in child sections do not make the parent stale.

## Exit codes

| Code | Meaning |
|---|---|
| `0` | No diagnostic at or above `[policy] fail_on` (default `error`). |
| `1` | A diagnostic at or above `fail_on`; also a refused `accept`. |
| `2` | Usage, configuration or execution error (the message names the file). |

## JSON output

`stumble check --format json` writes one JSON object (2-space indent, trailing newline) with `schema_version: 1`:

```json
{
  "schema_version": 1,
  "tool": {"name": "stumble", "version": "0.1.0-dev"},
  "summary": {
    "errors": 1, "warnings": 0, "notices": 0, "suppressed": 0,
    "skipped": {"outside_repository": 0, "url": 2, "excluded": 0},
    "unreported_bare_identifiers": {"ambiguous": 0, "unresolved": 0}
  },
  "analyzers": [{"name": "go", "mode": "syntactic", "status": "complete"}],
  "diagnostics": [
    {
      "rule": "BROKEN_REFERENCE",
      "severity": "error",
      "message": "Link target `missing.md` does not exist.",
      "document": {"path": "docs/guide.md", "line": 3}
    }
  ]
}
```

(Shown compacted; the real output is indented.) Diagnostics are sorted by document, line, rule, link and reference text, so the same input always gives the same bytes. Optional diagnostic keys (`document.section`, `analyzer`, `occurrences`, `link`, `reference`, `target`, `recorded_target`, `changed`, `candidates`, `links`) appear only when they have a value. Adding keys does not change `schema_version`; consumers must ignore unknown keys. The complete field list is in [docs/init-plan.md](docs/init-plan.md) section 13.1. `stumble context --format json` has its own schema (section 13.2).

## CI

```yaml
# .github/workflows/docs.yml
name: documentation
on: [pull_request]
jobs:
  stumble:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with:
          go-version: "1.27"
      - run: go install github.com/shutx-net/stumble/cmd/stumble@<version>   # a release tag or commit
      - run: stumble check
```

Pin the Stumble version by replacing `<version>` with a release tag or a commit hash (no release has been tagged yet): the baseline written on a developer machine must be comparable in CI.

## Design documents

The design is written in Japanese:

- [docs/init-plan.md](docs/init-plan.md): the full design, rules, file formats and acceptance criteria.
- [docs/phase1.md](docs/phase1.md): the Phase 1 scope and work items.

## License

Apache-2.0. See [LICENSE](LICENSE).
