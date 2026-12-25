package codex

import (
	"fmt"
	"strings"

	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/ruleproof"
	claudesource "github.com/rezzminator/engine-sync/internal/source"
)

// RuleSet is one rules directory compiled for Codex and OpenCode, which load
// no rule by path and filter none per loop themselves.
type RuleSet struct {
	// Body is every always-on rule, transformed, and every path-scoped rule's
	// read-on-match pointer, each under its `<!-- rule: … -->` line, in sorted
	// relative-path order; "" when none.
	Body string
	// Unscoped is Body without the pointers of the Scoped rules, for an engine
	// whose rule hook delivers them (package ruleproof).
	Unscoped string
	// Scoped are the paths of the path-scoped rules the hook delivers.
	Scoped []string
	// Pointed are the path-scoped rules no hook reads: pointers in Unscoped too.
	Pointed []string
	// Targeted are always-on rules with a `visible-to:` key:
	// compiled like any other, so they reach every Codex and OpenCode loop.
	Targeted []string
	Broken   []string // RULE-UNREADABLE, RULE-FRONTMATTER and RULE-FENCE rows: each rule skipped
}

// CompileRules compiles rules, read from the directory label names in the
// compiled text, with transform, the body transform CLAUDE.md gets for
// AGENTS.md.
func CompileRules(rules []claudesource.Rule, label string, transform func(body, source string) string) RuleSet {
	var set RuleSet
	var blocks, unscoped []string
	for _, rule := range rules {
		if rule.ReadErr != nil {
			set.Broken = append(set.Broken, fmt.Sprintf("RULE-UNREADABLE %s: %v", rule.Path, rule.ReadErr))
			continue
		}
		if rule.ParseErr != nil {
			set.Broken = append(set.Broken, fmt.Sprintf("RULE-FRONTMATTER %s: %v", rule.Path, rule.ParseErr))
			continue
		}
		name := label + "/" + rule.Rel
		readAt := name
		if rule.Label != "" {
			name, readAt = rule.Label, rule.ReadAt
		}
		if rule.Scope != nil {
			pointer := "<!-- rule: " + name + " (path-scoped) -->\nBefore working on a file matching `" +
				strings.Join(rule.Scope, "`, `") + "`, read " + readAt + " and follow it.\n"
			blocks = append(blocks, pointer)
			if rule.Unhooked {
				set.Pointed, unscoped = append(set.Pointed, rule.Path), append(unscoped, pointer)
			} else {
				set.Scoped = append(set.Scoped, rule.Path)
			}
			continue
		}
		compiled := strings.TrimSpace(transform(rule.Body, rule.Path))
		if strings.Contains(compiled, artifact.RulesBegin) || strings.Contains(compiled, artifact.RulesEnd) {
			// Compiled, it would leave two fences in a Codex home's AGENTS.md,
			// which every later run then refuses.
			set.Broken = append(set.Broken, fmt.Sprintf("RULE-FENCE %s: the body holds the engine-sync rules fence line", rule.Path))
			continue
		}
		if rule.VisibleTo {
			set.Targeted = append(set.Targeted, rule.Path)
		}
		block := "<!-- rule: " + name + " -->\n" + compiled + "\n"
		blocks, unscoped = append(blocks, block), append(unscoped, block)
	}
	set.Body, set.Unscoped = strings.Join(blocks, "\n"), strings.Join(unscoped, "\n")
	return set
}

// For is the compiled text for a reader with this verdict on its rule hook.
func (s RuleSet) For(hook ruleproof.Verdict) string {
	if hook.Proven {
		return s.Unscoped
	}
	return s.Body
}

// ruleTransformWith is the transform a rule body gets under options: the one
// CLAUDE.md gets for AGENTS.md.
func ruleTransformWith(options TransformOptions) func(body, source string) string {
	options.Kind = "orientation"
	options.ReplaceClaudeFile = true
	return func(body, source string) string {
		options.Path = source
		return transformMarkdown(body, options)
	}
}
