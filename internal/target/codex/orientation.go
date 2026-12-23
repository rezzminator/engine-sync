package codex

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/diag"
	"github.com/rezzminator/engine-sync/internal/paths"
	reconciler "github.com/rezzminator/engine-sync/internal/reconcile"
	"github.com/rezzminator/engine-sync/internal/ruleproof"
	claudesource "github.com/rezzminator/engine-sync/internal/source"
)

func generatedHeader(source string) string {
	return artifact.Marker(artifact.Markdown, source)
}

func compileSourceMarkdown(source string, options TransformOptions, problem func(string)) (string, bool) {
	raw, err := options.Source.Read(source)
	if err != nil {
		problem(fmt.Sprintf("read %s: %v", source, err))
		return "", false
	}
	options.Kind = "orientation"
	options.Path = source
	return transformMarkdown(string(raw), options), true
}

// RuleTransform returns the transform a global rule body gets: the one
// CLAUDE.md gets for AGENTS.md (command and model rewrites, the configured
// rewrites, CLAUDE.md references), with commandDir's commands as the roster.
// problems name a roster that could not be read, so a failure to look never
// ships a rule's /command untransformed as if no command existed; warnings
// name the command links the roster skipped.
func RuleTransform(commandDir string, agents map[string]string, policy config.Config) (transform func(body, source string) string, problems, warnings []string) {
	result := Result{}
	options := TransformOptions{Review: policy.Codex.Review, ModelMap: policy.Codex.ModelMap, Commands: discoverCommandRosterIn(commandDir, nil, &result), Rewrites: policy.Rewrites, Agents: agents}
	return ruleTransformWith(options), result.Problems, result.Warnings
}

// projectRender is what every artifact of one project's render shares: its
// projects, its /command roster and the transform they set.
type projectRender struct {
	root      string
	home      string
	policy    config.Config
	cfg       Config
	result    Result
	projects  []string
	roster    map[string]string
	transform TransformOptions
	// kept names, by problem, the output it costs: that output stays as it is.
	kept map[string]string
	// ruleHook is the verdict on this machine's rule hooks; nil until asked.
	ruleHook *ruleproof.Verdict
	notes    []diag.Diagnostic
}

// hookVerdict asks once whether every engine reading this project gets its
// path-scoped rules from the hook; a verdict that could not be reached is
// unproven.
func (r *projectRender) hookVerdict(judge func(ruleproof.Install, []string) ruleproof.Verdict) ruleproof.Verdict {
	if r.ruleHook != nil {
		return *r.ruleHook
	}
	verdict := ruleproof.Verdict{}
	targets, err := config.ResolveTargets(paths.Getenv, r.home, r.policy, config.Targets{})
	if err != nil {
		verdict.Reason = err.Error()
	} else {
		verdict = judge(ruleproof.Install{Home: r.home, ClaudeDir: targets.ClaudeConfigDirs[0], Get: paths.Getenv, Now: time.Now}, *targets.CodexHomes)
	}
	r.ruleHook = &verdict
	return verdict
}

// note adds an informational row about the orientation.
func (r *projectRender) note(path, message string) {
	r.notes = append(r.notes, diag.Diagnostic{Severity: diag.Warning, Path: path, Message: "ORIENTATION " + message})
}

// keep reports messages as problems of the output at path, built from
// source: a problem there keeps that output as it is and costs only it.
func (r *projectRender) keep(path, source string, messages ...string) artifact.Artifact {
	for _, message := range messages {
		r.result.Problems = append(r.result.Problems, message)
		r.kept[message] = path
	}
	return artifact.Artifact{Path: path, Kept: &artifact.SourceLink{Path: source}}
}

func newProjectRender(p *claudesource.Project, cfgAll config.Config) *projectRender {
	r := &projectRender{root: p.Root, home: p.Home, policy: cfgAll, cfg: cfgAll.Codex, kept: map[string]string{}}
	if p.Workbench {
		r.cfg.GlobalCommands = false
	}
	r.result = Result{Warnings: []string{}, Problems: []string{}, Dangling: []string{}, Source: p}
	r.projects = discoverProjects(r.root, r.cfg, &r.result, cfgAll.WorkbenchMarker)
	r.roster = discoverCommandRoster(r.root, r.cfg, &r.result)
	for _, rel := range cfgAll.CommandDirs {
		for name, value := range discoverCommandRosterIn(filepath.Join(r.root, rel), r.cfg.ExcludeDirs, &r.result) {
			r.roster[name] = value
		}
	}
	if p.SourceCommandDir != "" {
		for name, value := range discoverCommandRosterIn(p.SourceCommandDir, nil, &r.result) {
			r.roster[name] = value
		}
	}
	r.transform = TransformOptions{Review: r.cfg.Review, ModelMap: r.cfg.ModelMap, Commands: r.roster, Source: r.result.Source, Rewrites: cfgAll.Rewrites}
	return r
}

// orientations compiles each project's AGENTS.md: its CLAUDE.md, then its own
// .claude/rules, then, at the root, codex.rootAdapter. One whose rules or
// adapter fail is kept as it is, its problems naming it.
func (r *projectRender) orientations() []artifact.Artifact {
	problem := func(message string) { r.result.Problems = append(r.result.Problems, message) }
	agentsDocumentTransform := r.transform
	agentsDocumentTransform.ReplaceClaudeFile = true
	var outputs []artifact.Artifact
	pointers := 0
	for _, project := range r.projects {
		src, path := filepath.Join(r.root, project, "CLAUDE.md"), filepath.Join(r.root, project, "AGENTS.md")
		content, ok := compileSourceMarkdown(src, agentsDocumentTransform, problem)
		if !ok {
			continue
		}
		if failed, ok := r.result.Source.RulesFailed[project]; ok {
			outputs = append(outputs, r.keep(path, src, failed))
			continue
		}
		rules := CompileRules(r.result.Source.Rules[project], filepath.ToSlash(filepath.Join(project, ".claude", "rules")), ruleTransformWith(r.transform))
		if len(rules.Broken) != 0 {
			outputs = append(outputs, r.keep(path, src, rules.Broken...))
			continue
		}
		body := rules.Body
		if len(rules.Scoped) != 0 {
			body = rules.For(r.hookVerdict(func(i ruleproof.Install, homes []string) ruleproof.Verdict { return i.Project(r.root, homes) }))
			pointers += len(rules.Scoped)
		}
		if body != "" {
			if !strings.HasSuffix(content, "\n") {
				content += "\n"
			}
			content += "\n" + body
		}
		if project == "." {
			adapter, err := config.RenderTemplate(r.cfg.RootAdapter, config.TemplateData{Engine: "Codex", Source: "CLAUDE.md", Root: "AGENTS.md", Models: r.cfg.ModelMap})
			if err != nil {
				outputs = append(outputs, r.keep(path, src, fmt.Sprintf("render codex.rootAdapter for %s: %v", src, err)))
				continue
			}
			content += adapter
		}
		rel, _ := filepath.Rel(r.root, src)
		outputs = append(outputs, artifact.Artifact{
			Path:    path,
			Content: []byte(generatedHeader(filepath.ToSlash(rel)) + "\n" + content), Source: src, Syntax: artifact.Markdown,
		})
	}
	if pointers != 0 && !r.ruleHook.Proven {
		r.note("", fmt.Sprintf("%d path-scoped project rule(s) reach Codex and OpenCode as AGENTS.md pointers, not by the rule hook: %s", pointers, r.ruleHook.Reason))
	}
	return outputs
}

// Orientations is every AGENTS.md the Codex build writes for p, which
// OpenCode reads too; problems name each one that could not compile, the
// source's and the /command roster's own problems left to the caller's report.
func Orientations(p claudesource.Project, cfgAll config.Config) (orientations []artifact.Artifact, problems []string) {
	r := newProjectRender(&p, cfgAll)
	before := len(r.result.Problems)
	orientations = r.orientations()
	return orientations, r.result.Problems[before:]
}

// docFallbackKey is the Codex setting naming the files it reads where a
// directory has no AGENTS.md; native orientation sets it to CLAUDE.md.
const docFallbackKey = "project_doc_fallback_filenames"

// docFallbackBlock is the owned region native orientation writes first in the
// project's .codex/config.toml, so TOML reads its key at the top level.
const docFallbackBlock = artifact.DocFallbackBegin + "\n" + docFallbackKey + ` = ["CLAUDE.md"]` + "\n" + artifact.DocFallbackEnd + "\n"

// docFallbackRegion matches the owned region wherever it sits, whatever it
// holds, with the one blank line placeDocFallback puts after it.
var docFallbackRegion = regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(artifact.DocFallbackBegin) + `\n(?:[^\n]*\n)*?` + regexp.QuoteMeta(artifact.DocFallbackEnd) + `(?:\n\n?|$)`)

// placeDocFallback is current, a .codex/config.toml at path, with the owned
// region removed and, when native, placed again at the very start of the
// file, before any table header; every other byte is kept. A hand-written
// top-level key listing CLAUDE.md leaves no region; one not listing it, an
// unpaired fence or a file that does not parse is a problem, and the file
// stays as it is.
func placeDocFallback(current, path string, native bool) (string, []string) {
	hand, unpaired := stripDocFallback(current, path)
	if unpaired != "" {
		return current, []string{unpaired}
	}
	if !native {
		return hand, nil
	}
	var document struct {
		Files []string `toml:"project_doc_fallback_filenames"`
	}
	meta, err := toml.Decode(hand, &document)
	if err != nil {
		return current, []string{fmt.Sprintf("%s %s: %v", reconciler.Unparseable, path, err)}
	}
	if meta.IsDefined(docFallbackKey) {
		if slices.Contains(document.Files, "CLAUDE.md") {
			return hand, nil
		}
		return current, []string{fmt.Sprintf(`%s %s — %s is hand-set without "CLAUDE.md", so Codex reads no CLAUDE.md here; add "CLAUDE.md" to it, or set "orientation": "compiled"`, reconciler.Conflict, path, docFallbackKey)}
	}
	// Blank lines leading the rest give way to the one after the region: the
	// MCP block alone opens with two, which would push the key down the file.
	if hand = strings.TrimLeft(hand, "\n"); hand == "" {
		return docFallbackBlock, nil
	}
	return docFallbackBlock + "\n" + hand, nil
}

// stripDocFallback is current without its owned region, or, when a fence is
// unpaired, the conflict naming it: a lazy match from an orphan BEGIN would
// run to a later region's END and take every hand-written byte between.
func stripDocFallback(current, path string) (string, string) {
	begins, ends := 0, 0
	for _, line := range strings.Split(current, "\n") {
		switch line {
		case artifact.DocFallbackBegin:
			begins++
		case artifact.DocFallbackEnd:
			ends++
		}
	}
	hand := docFallbackRegion.ReplaceAllString(current, "")
	if begins != ends || strings.Contains(hand, artifact.DocFallbackBegin) || strings.Contains(hand, artifact.DocFallbackEnd) {
		return current, fmt.Sprintf("%s %s: an unpaired %s fence — hand-fix or remove its BEGIN and END lines", reconciler.Conflict, path, docFallbackKey)
	}
	return hand, ""
}

// withDocFallback has output, the project's .codex/config.toml region
// artifact, place or remove the owned fallback region after its own merge.
func withDocFallback(output artifact.Artifact, native bool) artifact.Artifact {
	merge := output.Merge
	output.Merge = func(current []byte) ([]byte, []string, []string) {
		// The region leaves before the MCP merge, which then sees the bytes
		// it sees without one, so the blank lines around its fence never grow.
		hand, unpaired := stripDocFallback(string(current), output.Path)
		if unpaired != "" {
			return current, nil, []string{unpaired}
		}
		content, warnings, problems := merge([]byte(hand))
		if len(problems) != 0 {
			return content, warnings, problems
		}
		placed, problems := placeDocFallback(string(content), output.Path, native)
		if len(problems) == 0 && placed != string(content) && placed != "" {
			if err := validateTOML(placed); err != nil {
				problems = append(problems, fmt.Sprintf("%s generated %s: %v", reconciler.Unparseable, output.Path, err))
			}
		}
		return []byte(placed), warnings, problems
	}
	// A conflict over the key is its own reason: .mcp.json built fine.
	output.KeptReason = func(problem string) string {
		if strings.HasPrefix(problem, string(reconciler.Conflict)+" ") && strings.Contains(problem, docFallbackKey+" is hand-set") {
			return docFallbackKey + ` is hand-set without "` + "CLAUDE.md" + `"`
		}
		return ""
	}
	return output
}

// nativeOrientations is what native orientation reads of each project: its
// CLAUDE.md as Codex reads it, for the size check, and one informational row
// for each hand-written AGENTS.md, which Codex and OpenCode read in its place,
// and for project rules or a codex.rootAdapter no channel carries (a proven
// rule hook carries the path-scoped rules).
func (r *projectRender) nativeOrientations() (documents []artifact.Artifact) {
	rules, scoped, unread := 0, 0, []string{}
	for _, project := range r.projects {
		src := filepath.Join(r.root, project, "CLAUDE.md")
		raw, err := r.transform.Source.Read(src)
		if err != nil {
			r.result.Problems = append(r.result.Problems, fmt.Sprintf("read %s: %v", src, err))
		} else {
			documents = append(documents, artifact.Artifact{Path: src, Content: raw, Source: src, Syntax: artifact.Markdown})
		}
		agents := filepath.Join(r.root, project, "AGENTS.md")
		switch header, err := paths.ReadHeader(agents); {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			r.note(agents, fmt.Sprintf("inspect %s: %v", agents, err))
		case !artifact.Claims(string(header)):
			r.note(agents, agents+" is hand-written: Codex and OpenCode read it in place of CLAUDE.md")
		}
		for _, rule := range r.result.Source.Rules[project] {
			if rule.Scope == nil {
				rules++
			} else {
				scoped++
			}
		}
		if failed, ok := r.result.Source.RulesFailed[project]; ok {
			unread = append(unread, "unread: "+failed)
		}
	}
	if scoped != 0 {
		if hook := r.hookVerdict(ruleproof.Install.Engines); hook.Proven {
			scoped = 0
		} else {
			unread = append(unread, fmt.Sprintf("%d of them path-scoped, which the rule hook would deliver: %s", scoped, hook.Reason))
		}
		rules += scoped
	}
	// The default adapter only describes a compiled AGENTS.md: it carries nothing.
	adapter := r.cfg.RootAdapter != "" && r.cfg.RootAdapter != config.Default().Codex.RootAdapter
	if rules != 0 || len(unread) != 0 || adapter {
		message := fmt.Sprintf("native: %d project rule file(s)", rules)
		if adapter {
			message += " and codex.rootAdapter"
		}
		message += ` reach no Codex or OpenCode session; "orientation": "compiled" carries them in AGENTS.md`
		if len(unread) != 0 {
			message += "; " + strings.Join(unread, "; ")
		}
		r.note("", message)
	}
	return documents
}
