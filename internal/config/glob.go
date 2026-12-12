package config

import (
	"fmt"
	"path"
	"strings"
)

// Match reports whether the slash-separated, repository-relative name matches
// the pattern. The semantics are the same on every OS (init-plan §11):
//   - matching is anchored and case-sensitive;
//   - a segment that is exactly "**" matches zero or more whole segments;
//   - any other segment is matched by path.Match against one name segment.
func Match(pattern, name string) bool {
	ps := strings.Split(pattern, "/")
	var ns []string
	if name != "" {
		ns = strings.Split(name, "/")
	}
	// dp[i][j] reports whether ps[i:] matches ns[j:].
	dp := make([][]bool, len(ps)+1)
	for i := range dp {
		dp[i] = make([]bool, len(ns)+1)
	}
	dp[len(ps)][len(ns)] = true
	for i := len(ps) - 1; i >= 0; i-- {
		for j := len(ns); j >= 0; j-- {
			if ps[i] == "**" {
				dp[i][j] = dp[i+1][j] || (j < len(ns) && dp[i][j+1])
				continue
			}
			if j == len(ns) {
				continue
			}
			ok, err := path.Match(ps[i], ns[j])
			dp[i][j] = err == nil && ok && dp[i+1][j+1]
		}
	}
	return dp[0][0]
}

// CanPruneDir reports whether a walk can skip the directory dir (and
// everything below it) because pattern has the form "<prefix>/**" and prefix
// matches dir.
func CanPruneDir(pattern, dir string) bool {
	prefix, ok := strings.CutSuffix(pattern, "/**")
	return ok && prefix != "" && Match(prefix, dir)
}

// ValidatePattern reports a malformed glob pattern.
func ValidatePattern(pattern string) error {
	if pattern == "" {
		return fmt.Errorf("empty pattern")
	}
	if strings.HasPrefix(pattern, "/") {
		return fmt.Errorf("pattern %q must be relative to the repository root and must not start with \"/\"", pattern)
	}
	for _, seg := range strings.Split(pattern, "/") {
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, ""); err != nil {
			return fmt.Errorf("pattern %q is malformed: %w", pattern, err)
		}
	}
	return nil
}

func matchAny(patterns []string, name string) bool {
	for _, p := range patterns {
		if Match(p, name) {
			return true
		}
	}
	return false
}
