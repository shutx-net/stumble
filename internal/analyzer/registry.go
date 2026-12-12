package analyzer

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// Registry holds the analyzers of a build and selects files for them by
// extension. The core knows analyzers only through a Registry, so adding a
// language means registering one more Analyzer.
type Registry struct {
	analyzers []Analyzer // sorted by name
	infos     []Info     // parallel to analyzers
	byExt     map[string]string
}

// New builds a registry. Two analyzers with the same name, or with the same
// extension, are a programming error and are reported as one, as is an invalid
// capability declaration.
func New(analyzers ...Analyzer) (*Registry, error) {
	type entry struct {
		a    Analyzer
		info Info
	}
	entries := make([]entry, 0, len(analyzers))
	for _, a := range analyzers {
		info := a.Info()
		if problems := ValidateInfo(info); len(problems) > 0 {
			return nil, fmt.Errorf("analyzer %q: %s", info.Name, strings.Join(problems, "; "))
		}
		entries = append(entries, entry{a, info})
	}
	slices.SortStableFunc(entries, func(x, y entry) int { return strings.Compare(x.info.Name, y.info.Name) })
	r := &Registry{byExt: map[string]string{}}
	for i, e := range entries {
		if i > 0 && entries[i-1].info.Name == e.info.Name {
			return nil, fmt.Errorf("analyzer %q is registered twice", e.info.Name)
		}
		for _, ext := range e.info.Extensions {
			if other, taken := r.byExt[ext]; taken {
				return nil, fmt.Errorf("extension %q is claimed by both %q and %q", ext, other, e.info.Name)
			}
			r.byExt[ext] = e.info.Name
		}
		r.analyzers = append(r.analyzers, e.a)
		r.infos = append(r.infos, e.info)
	}
	return r, nil
}

// Analyzers returns the registered analyzers sorted by name.
func (r *Registry) Analyzers() []Analyzer {
	return slices.Clone(r.analyzers)
}

// Info returns the capability declaration of the named analyzer.
func (r *Registry) Info(name string) (Info, bool) {
	for _, info := range r.infos {
		if info.Name == name {
			return info, true
		}
	}
	return Info{}, false
}

// Setting is the configuration of one analyzer ([analyzers.<name>]).
type Setting struct {
	Mode     string
	Required bool
}

// EffectiveMode returns the mode an analyzer runs in for the requested mode and
// whether a request for precise mode fell back to syntactic. Precise mode is
// not enabled in Phase 1 (init-plan section 6.3): it needs a permission that
// comes from outside the repository.
func EffectiveMode(requested string) (mode string, preciseFallback bool) {
	if requested == ModePrecise {
		return ModeSyntactic, true
	}
	return ModeSyntactic, false
}

// Run is the outcome of one analyzer in one run.
type Run struct {
	Info     Info
	Mode     string // the mode the analyzer ran in
	Required bool
	// PreciseFallback is true when precise mode was requested but the
	// analyzer ran in syntactic mode.
	PreciseFallback bool
	Status          string
	Result          Result
	// FileCount is the number of files the analyzer was asked to analyze.
	FileCount int
}

// Unavailable is an analyzer named in the configuration that is not
// registered.
type Unavailable struct {
	Name string
	Mode string
}

// Outcome is the result of running the registry.
type Outcome struct {
	Runs        []Run         // sorted by analyzer name
	Unavailable []Unavailable // sorted by name
}

// Run runs every registered analyzer on the files that match its extensions.
// settings holds the configured analyzers; a registered analyzer without an
// entry runs in syntactic mode and is not required. Configured analyzers that
// are not registered are reported as unavailable and never started.
//
// An analyzer that returns an error, panics, or returns a result that fails
// Validate gets the status failed.
func (r *Registry) Run(ctx context.Context, fsys fs.FS, files []string, settings map[string]Setting) Outcome {
	files = slices.Clone(files)
	slices.Sort(files)
	var out Outcome
	for i, a := range r.analyzers {
		info := r.infos[i]
		setting, configured := settings[info.Name]
		requested := setting.Mode
		if !configured || requested == "" {
			requested = ModeSyntactic
		}
		mode, fallback := EffectiveMode(requested)
		var matched []string
		for _, f := range files {
			if slices.Contains(info.Extensions, path.Ext(f)) {
				matched = append(matched, f)
			}
		}
		req := Request{Files: matched, Mode: mode, FS: fsys}
		res := safeAnalyze(ctx, a, req)
		if res.Status != StatusFailed {
			if problems := Validate(info, req, res); len(problems) > 0 {
				res = invalidResult(problems)
			}
		}
		out.Runs = append(out.Runs, Run{
			Info:            info,
			Mode:            mode,
			Required:        setting.Required,
			PreciseFallback: fallback,
			Status:          res.Status,
			Result:          res,
			FileCount:       len(matched),
		})
	}
	for name, s := range settings {
		if _, ok := r.Info(name); !ok {
			out.Unavailable = append(out.Unavailable, Unavailable{Name: name, Mode: s.Mode})
		}
	}
	slices.SortFunc(out.Unavailable, func(x, y Unavailable) int { return strings.Compare(x.Name, y.Name) })
	return out
}

func failedResult(message string) Result {
	return Result{Status: StatusFailed, Diagnostics: []Diagnostic{{Message: message}}}
}

func invalidResult(problems []string) Result {
	res := Result{Status: StatusFailed}
	for _, p := range problems {
		res.Diagnostics = append(res.Diagnostics, Diagnostic{Message: "invalid analyzer output: " + p})
	}
	return res
}

// safeAnalyze calls the analyzer and turns an error or a panic into a failed
// result, so one analyzer cannot take the run down.
func safeAnalyze(ctx context.Context, a Analyzer, req Request) (res Result) {
	defer func() {
		if p := recover(); p != nil {
			res = failedResult(fmt.Sprintf("analyzer panicked: %v", p))
		}
	}()
	res, err := a.Analyze(ctx, req)
	if err != nil {
		return failedResult(err.Error())
	}
	return res
}
