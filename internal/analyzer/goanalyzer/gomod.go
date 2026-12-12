package goanalyzer

import (
	"errors"
	"strconv"
	"strings"
)

// parseModulePath returns the path of the module directive of a go.mod file.
// It reads nothing else: not the go version, requirements or replacements. It
// accepts the single-line and the parenthesized form, quoted paths, and
// comments.
func parseModulePath(data []byte) (string, error) {
	block := "" // the verb of the open parenthesized block
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(stripComment(line))
		if line == "" {
			continue
		}
		if block != "" {
			if line == ")" {
				block = ""
				continue
			}
			if block == "module" {
				return unquoteModulePath(line)
			}
			continue
		}
		verb, rest, _ := strings.Cut(line, " ")
		rest = strings.TrimSpace(rest)
		switch {
		case rest == "(":
			block = verb
		case verb == "module":
			return unquoteModulePath(rest)
		}
	}
	return "", errors.New("no module directive")
}

// stripComment removes a trailing // comment that is not inside quotes.
func stripComment(line string) string {
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '`':
			quote = c
		case c == '/' && i+1 < len(line) && line[i+1] == '/':
			return line[:i]
		}
	}
	return line
}

func unquoteModulePath(s string) (string, error) {
	if s == "" {
		return "", errors.New("empty module path")
	}
	switch s[0] {
	case '"':
		u, err := strconv.Unquote(s)
		if err != nil {
			return "", errors.New("malformed module path " + s)
		}
		s = u
	case '`':
		if len(s) < 2 || s[len(s)-1] != '`' {
			return "", errors.New("malformed module path " + s)
		}
		s = s[1 : len(s)-1]
	}
	if s == "" || strings.ContainsAny(s, " \t\r") {
		return "", errors.New("malformed module path " + strconv.Quote(s))
	}
	return s, nil
}
