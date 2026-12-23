package ruledelivery

import (
	"path"
	"strings"
)

// globs is one rule's `paths:` list. Claude Code matches it with the npm
// package `ignore`; written here because no Go library keeps its three
// differences from .gitignore: case ignored, braces expanded, and a pattern
// that matches a directory covering every file below it.
type globs []glob

type glob struct {
	negated, directory bool
	segments           []string
}

func compileGlobs(scope []string) globs {
	var list globs
	for _, entry := range scope {
		for _, item := range splitOutsideBraces(entry) {
			for _, pattern := range expandBraces(strings.TrimSpace(item)) {
				if g, ok := compileGlob(pattern); ok {
					list = append(list, g)
				}
			}
		}
	}
	return list
}

func compileGlob(pattern string) (glob, bool) {
	if pattern == "" || strings.HasPrefix(pattern, "#") {
		return glob{}, false
	}
	var g glob
	if rest, ok := strings.CutPrefix(pattern, "!"); ok {
		g.negated, pattern = true, rest
	}
	if rest, ok := strings.CutSuffix(pattern, "/"); ok {
		g.directory, pattern = true, rest
	}
	anchored := strings.Contains(pattern, "/")
	pattern = strings.ToLower(strings.TrimPrefix(pattern, "/"))
	if pattern == "" {
		return glob{}, false
	}
	g.segments = strings.Split(strings.ReplaceAll(pattern, "[!", "[^"), "/")
	if !anchored {
		g.segments = append([]string{"**"}, g.segments...)
	}
	return g, true
}

// match reports whether rel, slash-separated below the globs' base, is
// matched itself or lies in a matched directory.
func (list globs) match(rel string) bool {
	parts := strings.Split(strings.ToLower(rel), "/")
	for end := 1; end <= len(parts); end++ {
		if list.matchOne(parts[:end], end < len(parts)) {
			return true
		}
	}
	return false
}

// matchOne is the last pattern's word on one path.
func (list globs) matchOne(parts []string, directory bool) bool {
	matched := false
	for _, g := range list {
		if g.negated == matched && (directory || !g.directory) && matchSegments(g.segments, parts) {
			matched = !g.negated
		}
	}
	return matched
}

func matchSegments(pattern, parts []string) bool {
	for len(pattern) != 0 {
		if pattern[0] == "**" {
			if len(pattern) == 1 {
				return len(parts) != 0
			}
			for skip := range len(parts) + 1 {
				if matchSegments(pattern[1:], parts[skip:]) {
					return true
				}
			}
			return false
		}
		if len(parts) == 0 {
			return false
		}
		// A malformed class matches nothing, as in Claude Code.
		if ok, err := path.Match(pattern[0], parts[0]); err != nil || !ok {
			return false
		}
		pattern, parts = pattern[1:], parts[1:]
	}
	return len(parts) == 0
}

// splitOutsideBraces cuts text at each comma no brace holds.
func splitOutsideBraces(text string) []string {
	var items []string
	depth, start := 0, 0
	for i, c := range text {
		switch {
		case c == '{':
			depth++
		case c == '}' && depth > 0:
			depth--
		case c == ',' && depth == 0:
			items = append(items, text[start:i])
			start = i + 1
		}
	}
	return append(items, text[start:])
}

// expandBraces is every spelling of `{a,b}` alternatives, nested ones too; a
// group without a comma (`{1..3}`) and an unclosed one stay as written.
func expandBraces(pattern string) []string {
	for open := strings.IndexByte(pattern, '{'); open >= 0; {
		depth, end := 0, -1
		for i := open; i < len(pattern) && end < 0; i++ {
			switch pattern[i] {
			case '{':
				depth++
			case '}':
				if depth--; depth == 0 {
					end = i
				}
			}
		}
		if end < 0 {
			return []string{pattern}
		}
		if items := splitOutsideBraces(pattern[open+1 : end]); len(items) > 1 {
			var all []string
			for _, item := range items {
				all = append(all, expandBraces(pattern[:open]+item+pattern[end+1:])...)
			}
			return all
		}
		next := strings.IndexByte(pattern[open+1:], '{')
		if next < 0 {
			break
		}
		open += 1 + next
	}
	return []string{pattern}
}
