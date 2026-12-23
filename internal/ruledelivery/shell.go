package ruledelivery

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// shellCommand is one parsed command line; file is nil when neither dialect
// parses it.
type shellCommand struct {
	text string
	file *syntax.File
}

func parseShell(text string) shellCommand {
	for _, dialect := range []syntax.LangVariant{syntax.LangBash, syntax.LangZsh} {
		if file, err := syntax.NewParser(syntax.Variant(dialect)).Parse(strings.NewReader(text), ""); err == nil {
			return shellCommand{text, file}
		}
	}
	return shellCommand{text: text}
}

// files are the files the command names, relative names followed through each
// `cd` and directory flag.
// shortcut: a name the text does not hold (a variable set elsewhere, a loop
// variable, a path only the output prints, a script's own file) is not found,
// upgrade by reading the engine's list of touched files once it gives one.
func (s shellCommand) files(cwd, home string) []string {
	w := &walker{home: home, nested: 3, found: &[]string{}}
	w.scope = scope{cwd: cwd, vars: map[string]string{"HOME": home, "PWD": cwd}}
	if s.file == nil {
		// Unparsed text still names files: every bare word that exists.
		for _, word := range strings.FieldsFunc(s.text, func(c rune) bool { return strings.ContainsRune(" \t\n;|&()<>\"'`", c) }) {
			if path := absolute(word, cwd); isFile(path) {
				w.keep(path)
			}
		}
		return *w.found
	}
	w.statements(s.file.Stmts)
	return *w.found
}

// scope is the shell state a word resolves in; cwd is "" once a `cd` went
// where the text does not say.
type scope struct {
	cwd  string
	vars map[string]string
}

type walker struct {
	scope
	home   string
	nested int // how deep `sh -c` text is still read
	found  *[]string
	stack  []string // the directories pushd left
}

// apart runs visit in a subshell's copy of the scope.
func (w *walker) apart(visit func(*walker)) {
	inner := *w
	inner.stack = slices.Clone(w.stack)
	inner.vars = map[string]string{}
	for name, value := range w.vars {
		inner.vars[name] = value
	}
	visit(&inner)
}

func (w *walker) statements(list []*syntax.Stmt) {
	for _, stmt := range list {
		w.statement(stmt)
	}
}

func (w *walker) statement(stmt *syntax.Stmt) {
	if stmt == nil {
		return
	}
	for _, redirect := range stmt.Redirs {
		switch redirect.Op {
		case syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc, syntax.DplIn, syntax.DplOut:
			w.substitutions(redirect.Word)
			continue
		}
		for _, name := range w.words([]*syntax.Word{redirect.Word}) {
			w.name(name, w.cwd, redirect.Op != syntax.RdrIn)
		}
	}
	switch cmd := stmt.Cmd.(type) {
	case *syntax.CallExpr:
		w.call(cmd, stmt.Redirs)
	case *syntax.BinaryCmd:
		if cmd.Op == syntax.AndStmt || cmd.Op == syntax.OrStmt {
			w.statement(cmd.X)
			w.statement(cmd.Y)
			return
		}
		w.apart(func(in *walker) { in.statement(cmd.X) })
		w.apart(func(in *walker) { in.statement(cmd.Y) })
	case *syntax.Subshell:
		w.apart(func(in *walker) { in.statements(cmd.Stmts) })
	case *syntax.Block:
		w.statements(cmd.Stmts)
	case *syntax.IfClause:
		for clause := cmd; clause != nil; clause = clause.Else {
			w.statements(clause.Cond)
			w.statements(clause.Then)
		}
	case *syntax.WhileClause:
		w.statements(cmd.Cond)
		w.statements(cmd.Do)
	case *syntax.ForClause:
		if items, ok := cmd.Loop.(*syntax.WordIter); ok {
			for _, name := range w.words(items.Items) {
				w.name(name, w.cwd, false)
			}
			delete(w.vars, items.Name.Value)
		}
		w.statements(cmd.Do)
	case *syntax.CaseClause:
		for _, item := range cmd.Items {
			w.statements(item.Stmts)
		}
	case *syntax.TimeClause:
		w.statement(cmd.Stmt)
	case *syntax.CoprocClause:
		w.statement(cmd.Stmt)
	case *syntax.DeclClause:
		w.assign(cmd.Args)
	case *syntax.TestClause:
		syntax.Walk(cmd, func(node syntax.Node) bool {
			if word, ok := node.(*syntax.Word); ok {
				for _, name := range w.words([]*syntax.Word{word}) {
					w.name(name, w.cwd, false)
				}
				return false
			}
			return true
		})
	}
}

func (w *walker) assign(list []*syntax.Assign) {
	for _, assign := range list {
		if assign.Name == nil {
			continue
		}
		delete(w.vars, assign.Name.Value)
		if assign.Value == nil || assign.Append || assign.Index != nil {
			continue
		}
		if values := w.words([]*syntax.Word{assign.Value}); len(values) == 1 {
			w.vars[assign.Name.Value] = values[0]
		}
	}
}

// directoryFlags move every relative name of the command they are given to.
var directoryFlags = []string{"-C", "--directory", "--cwd", "--prefix", "--dir"}

func (w *walker) call(cmd *syntax.CallExpr, redirects []*syntax.Redirect) {
	if len(cmd.Args) == 0 {
		w.assign(cmd.Assigns)
		return
	}
	args := w.words(cmd.Args)
	if len(args) == 0 {
		return
	}
	program, args := args[0], args[1:]
	name := filepath.Base(program)
	switch name {
	case "echo", "printf", "true", ":":
		return
	case "popd":
		if last := len(w.stack) - 1; last >= 0 {
			w.enter(w.stack[last])
			w.stack = w.stack[:last]
		}
		return
	case "cd", "pushd":
		if name == "pushd" {
			w.stack = append(w.stack, w.cwd)
		}
		w.changeDirectory(args, len(cmd.Args)-1)
		return
	case "eval":
		w.read(strings.Join(args, " "))
		return
	case "apply_patch", "applypatch":
		patch := strings.Join(args, "\n")
		for _, redirect := range redirects {
			if redirect.Hdoc != nil {
				patch += "\n" + redirect.Hdoc.Lit()
			}
		}
		for _, path := range patchFiles(patch, w.cwd) {
			w.keep(path)
		}
		return
	}
	if slices.Contains([]string{"sh", "bash", "zsh", "dash"}, name) {
		for i, arg := range args {
			if strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.HasSuffix(arg, "c") && i+1 < len(args) {
				w.read(args[i+1])
				return
			}
		}
	}
	if strings.Contains(program, "/") {
		w.name(program, w.cwd, false)
	}
	base := w.cwd
	for i, arg := range args {
		flag, value, joined := strings.Cut(arg, "=")
		if attached, ok := strings.CutPrefix(arg, "-C"); ok && attached != "" {
			flag, value, joined = "-C", attached, true
		}
		if !slices.Contains(directoryFlags, flag) {
			continue
		}
		if !joined && i+1 < len(args) {
			value = args[i+1]
		}
		if dir := absolute(value, base); value != "" && (base != "" || filepath.IsAbs(value)) && isDirectory(dir) {
			base = dir
		}
	}
	for _, arg := range args {
		if name == "git" {
			if _, inTree, ok := strings.Cut(arg, ":"); ok && base != "" && inTree != "" {
				w.name(inTree, base, false)
				if root := gitRoot(base, w.home); root != "" {
					w.name(inTree, root, false)
				}
			}
		}
		w.name(arg, base, false)
	}
}

func (w *walker) changeDirectory(args []string, written int) {
	args = slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return strings.HasPrefix(arg, "-") && arg != "-" })
	target := ""
	switch {
	case written == 0:
		target = w.home
	case len(args) != 1 || args[0] == "-":
	case filepath.IsAbs(args[0]) || w.cwd != "":
		target = absolute(args[0], w.cwd)
	}
	w.enter(target)
}

// enter moves the scope to target, "" when the text does not say where.
func (w *walker) enter(target string) {
	w.cwd = target
	if delete(w.vars, "PWD"); target != "" {
		w.vars["PWD"] = target
	}
}

// read walks text another shell runs.
func (w *walker) read(text string) {
	if inner := parseShell(text); w.nested > 0 && inner.file != nil {
		w.apart(func(in *walker) { in.nested--; in.statements(inner.file.Stmts) })
	}
}

// words are the fields the words expand to; one the text does not resolve is
// left out.
func (w *walker) words(list []*syntax.Word) []string {
	cfg := &expand.Config{ReadDir2: os.ReadDir, Env: expand.FuncEnviron(func(name string) string { return w.vars[name] })}
	var fields []string
	for _, word := range list {
		w.substitutions(word)
		if word == nil || !w.resolves(word) {
			continue
		}
		expanded, err := expand.Fields(cfg, word)
		if err != nil {
			continue
		}
		fields = append(fields, expanded...)
	}
	return fields
}

// substitutions visits the commands a word runs.
func (w *walker) substitutions(word *syntax.Word) {
	if word == nil {
		return
	}
	syntax.Walk(word, func(node syntax.Node) bool {
		switch sub := node.(type) {
		case *syntax.CmdSubst:
			w.apart(func(in *walker) { in.statements(sub.Stmts) })
			return false
		case *syntax.ProcSubst:
			w.apart(func(in *walker) { in.statements(sub.Stmts) })
			return false
		}
		return true
	})
}

// resolves reports a word whose value the text and the scope settle.
func (w *walker) resolves(word *syntax.Word) bool {
	known := true
	syntax.Walk(word, func(node syntax.Node) bool {
		switch part := node.(type) {
		case *syntax.ParamExp:
			_, set := w.vars[part.Param.Value]
			known = known && set && part.Index == nil
		case *syntax.CmdSubst, *syntax.ProcSubst, *syntax.ArithmExp, *syntax.ExtGlob:
			known = false
		}
		return known
	})
	return known
}

// literalWord is a word's value when it holds no expansion of any kind.
func literalWord(word *syntax.Word) (string, bool) {
	value := ""
	for _, part := range word.Parts {
		switch part := part.(type) {
		case *syntax.Lit:
			if strings.ContainsAny(part.Value, `*?[{~\`) {
				return "", false
			}
			value += part.Value
		case *syntax.SglQuoted:
			value += part.Value
		case *syntax.DblQuoted:
			inner, ok := literalWord(&syntax.Word{Parts: part.Parts})
			if !ok {
				return "", false
			}
			value += inner
		default:
			return "", false
		}
	}
	return value, true
}

var trailingPosition = regexp.MustCompile(`:[0-9:]*$|::.*$`)

// name keeps the file a word names below base: one that exists, one a
// redirection writes, or one that reads as a path in an existing directory,
// so a file created or already deleted by the call counts too.
func (w *walker) name(word, base string, written bool) {
	if option := strings.HasPrefix(word, "-"); option || strings.Contains(word, "=") {
		_, value, ok := strings.Cut(word, "=")
		if ok {
			w.name(value, base, false)
		}
		if option {
			return
		}
	}
	if word == "" || (base == "" && !filepath.IsAbs(word)) {
		return
	}
	path := absolute(word, base)
	if isFile(path) || (written && !isDirectory(path)) {
		w.keep(path)
		return
	}
	if bare := trailingPosition.ReplaceAllString(path, ""); bare != path && isFile(bare) {
		w.keep(bare)
		return
	}
	pathLike := strings.Contains(word, "/") || filepath.Ext(word) != ""
	if pathLike && !strings.ContainsAny(word, "*?[]{}$\n :=") && !isDirectory(path) && isDirectory(filepath.Dir(path)) {
		w.keep(path)
	}
}

func (w *walker) keep(path string) { *w.found = append(*w.found, path) }

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
