package ruledelivery

import (
	"os"
	"regexp"

	"mvdan.cc/sh/v3/syntax"
)

// nativeLoads are the files Claude Code itself loads rules for with a call's
// result, each with why the rule is waiting. It holds only shapes seen to
// load: a shape missing here sends a rule twice, a wrong one here loses it
// until the next call.
type nativeLoads map[string]string

// load is the wait of a rule covering files; "" when no hook may count on
// Claude Code for it.
func (n nativeLoads) load(files []string) string {
	wait := ""
	for _, file := range files {
		if why := n[file]; why == waitNative || wait == "" {
			wait = why
		}
	}
	return wait
}

var (
	lineCount = regexp.MustCompile(`^-[0-9]+$`)
	lineRange = regexp.MustCompile(`^[0-9]+(,[0-9]+)?p$`)
)

// nativeLoads reads a command as Claude Code does: a sequence of plain reads
// of one existing file each, or one lone search, which counts when it prints.
func (s shellCommand) nativeLoads(cwd, root string) nativeLoads {
	loads := nativeLoads{}
	calls, changed, ok := s.plainCalls(cwd)
	if !ok {
		return nil
	}
	for _, args := range calls {
		name, args := args[0], args[1:]
		why := waitNative
		switch {
		case name == "echo" || name == "printf" || name == "true":
			continue
		case (name == "grep" || name == "rg" || name == "egrep") && len(calls) == 1 && !changed:
			if len(args) == 3 && args[0] == "-n" {
				args = args[1:]
			}
			if len(args) != 2 {
				return nil
			}
			args, why = args[1:], waitOutput
		case name == "cat" && len(args) == 2 && args[0] == "-n", name == "sed" && len(args) == 3 && args[0] == "-n" && lineRange.MatchString(args[1]):
			args = args[len(args)-1:]
		case (name == "head" || name == "tail") && len(args) == 2 && lineCount.MatchString(args[0]):
			args = args[1:]
		case name == "head" && len(args) == 3 && args[0] == "-n" && lineCount.MatchString("-"+args[1]):
			args = args[2:]
		case name != "cat" && name != "head" && name != "tail" && name != "nl":
			return nil
		}
		if len(args) != 1 || args[0] == "" || args[0][0] == '-' {
			return nil
		}
		path := absolute(args[0], cwd)
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			return nil
		}
		if below(path, root) {
			loads[path] = why
		}
	}
	return loads
}

// plainCalls are the command's calls when all it does is run them in order,
// every word literal; changed reports a leading `cd` into cwd itself.
func (s shellCommand) plainCalls(cwd string) (calls [][]string, changed, ok bool) {
	if s.file == nil {
		return nil, false, false
	}
	ok = true
	var visit func(stmt *syntax.Stmt)
	visit = func(stmt *syntax.Stmt) {
		if len(stmt.Redirs) != 0 || stmt.Negated {
			ok = false
			return
		}
		switch cmd := stmt.Cmd.(type) {
		case *syntax.BinaryCmd:
			if cmd.Op != syntax.AndStmt {
				ok = false
				return
			}
			visit(cmd.X)
			visit(cmd.Y)
		case *syntax.CallExpr:
			var args []string
			for _, word := range cmd.Args {
				value, literal := literalWord(word)
				ok = ok && literal
				args = append(args, value)
			}
			if len(args) == 0 {
				ok = false
				return
			}
			if args[0] == "cd" {
				ok = ok && len(args) == 2 && args[1] == cwd && len(calls) == 0 && !changed && len(s.file.Stmts) == 1
				changed = true
				return
			}
			calls = append(calls, args)
		default:
			ok = false
		}
	}
	for _, stmt := range s.file.Stmts {
		visit(stmt)
	}
	return calls, changed, ok
}
