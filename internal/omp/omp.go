// Package omp turns agents written for omp, the oh-my-pi coding agent, into
// Claude Code agent files. It reads omp's form and never writes it.
package omp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/atomicfile"
	"github.com/rezzminator/engine-sync/internal/cliargs"
	"github.com/rezzminator/engine-sync/internal/machine"
	"github.com/rezzminator/engine-sync/internal/paths"
)

const Usage = "omp claude --source DIR --output DIR --map FILE [--check]"

// Command is `engine-sync omp claude`. guarded runs its body under the writer
// guard of one root.
func Command(args []string, stdout, stderr io.Writer, guarded func(root string, writes bool, body func() int) (int, error)) int {
	const usage = "usage: engine-sync " + Usage
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(stderr, usage)
		return 0
	}
	if len(args) == 0 || args[0] != "claude" {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	flags := cliargs.NewFlagSet("omp claude", usage, stderr)
	sourceDir := flags.String("source", "", "the folder of omp agents, *.md directly in it")
	output := flags.String("output", "", "the folder the Claude Code agent files go to")
	mapFile := flags.String("map", "", "the JSON map of the repository holding the agents")
	check := flags.Bool("check", false, "write nothing; name each stale, missing or extra file")
	if code, ok := cliargs.ParseFlags(flags, args[1:]); !ok {
		return code
	}
	if *sourceDir == "" || *output == "" || *mapFile == "" || flags.NArg() > 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintf(stderr, "engine-sync omp claude: %v\n", err)
		return cliargs.FailureCode(err)
	}
	root, err := outputRoot(*sourceDir, *output)
	if err != nil {
		return fail(err)
	}
	code, err := guarded(machine.GlobalRoot(root), !*check, func() int {
		p, err := planFiles(*sourceDir, *output, *mapFile)
		if err != nil {
			return fail(err)
		}
		if *check {
			return p.report(stdout)
		}
		if err := p.apply(stdout); err != nil {
			return fail(err)
		}
		return 0
	})
	if err != nil {
		return fail(err)
	}
	return code
}

// outputRoot is the physical output folder. omp's own folders are refused, as
// is the source folder: this command writes Claude Code files alone.
func outputRoot(sourceDir, output string) (string, error) {
	repository, folder, err := locateSource(sourceDir)
	if err != nil {
		return "", err
	}
	if output, err = filepath.Abs(output); err != nil {
		return "", err
	}
	physical, err := paths.PhysicalPath(output)
	if err != nil {
		return "", err
	}
	if physical == filepath.Join(repository, folder) {
		return "", fmt.Errorf("output %s is the source folder", output)
	}
	// Inside the repository only the path below its root counts: the checkout
	// itself may stand below an omp folder.
	inspected := physical
	if rel, err := filepath.Rel(repository, physical); err == nil && filepath.IsLocal(rel) {
		inspected = rel
	}
	for _, part := range strings.Split(inspected, string(filepath.Separator)) {
		if paths.FoldName(part) == ".omp" {
			return "", fmt.Errorf("output %s is in an omp folder; engine-sync writes nothing for omp", output)
		}
	}
	return physical, nil
}

// locateSource is the physical root of the repository holding sourceDir, and
// the folder's path in it, which the markers name.
func locateSource(sourceDir string) (repository, folder string, err error) {
	absolute, err := filepath.Abs(sourceDir)
	if err != nil {
		return "", "", err
	}
	physical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", "", fmt.Errorf("source: %w", err)
	}
	for dir := physical; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			folder, err := filepath.Rel(dir, physical)
			return dir, folder, err
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", "", fmt.Errorf("source: %w", err)
		}
		if dir == filepath.Dir(dir) {
			return "", "", fmt.Errorf("source %s is in no git repository; the generated marker names a path in one", sourceDir)
		}
	}
}

// plan is what a run would do to each file of the output folder.
type plan struct {
	output                                     string
	content                                    map[string][]byte
	missing, stale, extra, foreign, unmodified []string
}

func planFiles(sourceDir, output, mapFile string) (*plan, error) {
	m, err := loadAgentMap(mapFile)
	if err != nil {
		return nil, err
	}
	agents, err := loadAgents(sourceDir)
	if err != nil {
		return nil, err
	}
	repository, folder, err := locateSource(sourceDir)
	if err != nil {
		return nil, err
	}
	p := &plan{output: output}
	if p.content, err = convertAgents(agents, m, filepath.ToSlash(folder)); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(p.content))
	for name := range p.content {
		names = append(names, name)
	}
	entries, err := os.ReadDir(output)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("output: %w", err)
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".md" && p.content[entry.Name()] == nil {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	for _, name := range names {
		if err := p.judge(name, repository, folder); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// judge puts one file in its list. A file is this command's when it carries
// the omp marker and the source that marker names is ours or gone: a second
// source folder may render into the same output.
func (p *plan) judge(name, repository, folder string) error {
	file, want := filepath.Join(p.output, name), p.content[name]
	info, err := os.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) {
		p.missing = append(p.missing, name)
		return nil
	}
	if err != nil {
		return fmt.Errorf("output: %w", err)
	}
	owned := false
	var have []byte
	if info.Mode().IsRegular() {
		if have, err = paths.ReadRegular(file); err != nil {
			return fmt.Errorf("output: %w", err)
		}
		var from string
		if from, owned = artifact.OmpClaudeSource(string(have)); owned && from != filepath.ToSlash(filepath.Join(folder, name)) {
			_, err := os.Lstat(filepath.Join(repository, filepath.FromSlash(from)))
			owned = errors.Is(err, fs.ErrNotExist)
		}
	}
	switch {
	case owned && want == nil:
		p.extra = append(p.extra, name)
	case want == nil: // not ours, and in nobody's way
	case !owned:
		p.foreign = append(p.foreign, name)
	case bytes.Equal(have, want):
		p.unmodified = append(p.unmodified, name)
	default:
		p.stale = append(p.stale, name)
	}
	return nil
}

func (p *plan) report(stdout io.Writer) int {
	code := 0
	for _, list := range []struct {
		state string
		names []string
	}{{"stale", p.stale}, {"missing", p.missing}, {"extra", p.extra}, {"unmarked", p.foreign}} {
		for _, name := range list.names {
			fmt.Fprintf(stdout, "FAIL %s %s\n", list.state, filepath.Join(p.output, name))
			code = 1
		}
	}
	if code == 0 {
		fmt.Fprintln(stdout, "OMP CLAUDE CHECK PASS")
	}
	return code
}

func (p *plan) apply(stdout io.Writer) error {
	if len(p.foreign) > 0 {
		var problems []error
		for _, name := range p.foreign {
			problems = append(problems, fmt.Errorf("%s is not a file this command generated from this source; move it away", filepath.Join(p.output, name)))
		}
		return errors.Join(problems...)
	}
	for _, name := range slices.Concat(p.missing, p.stale) {
		if err := atomicfile.Write(filepath.Join(p.output, name), p.content[name], 0o644); err != nil {
			return err
		}
	}
	for _, name := range p.extra {
		if err := os.Remove(filepath.Join(p.output, name)); err != nil {
			return fmt.Errorf("output: %w", err)
		}
	}
	fmt.Fprintf(stdout, "OMP CLAUDE PASS wrote=%d unchanged=%d deleted=%d\n", len(p.missing)+len(p.stale), len(p.unmodified), len(p.extra))
	return nil
}
