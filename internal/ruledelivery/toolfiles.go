package ruledelivery

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// files are the absolute paths the call names, and those Claude Code loads
// rules for by itself.
func (p payload) files(r Request) (named []string, native nativeLoads) {
	native = nativeLoads{}
	in := p.ToolInput
	base := p.CWD
	if in.Workdir != "" {
		base = absolute(string(in.Workdir), p.CWD)
	}
	switch strings.ToLower(p.ToolName) {
	case "bash", "monitor":
		command := parseShell(string(in.Command))
		named = command.files(base, r.Home)
		if r.Engine == "claude" {
			native = command.nativeLoads(p.CWD, r.SessionRoot)
		}
	case "apply_patch", "patch":
		named = patchFiles(string(in.Command)+"\n"+string(in.PatchText), base)
	case "grep":
		if path := absolute(string(in.Path), base); in.Path != "" && isFile(path) {
			named = []string{path}
		}
	default:
		for _, value := range []text{in.FilePath, in.FilePathCase, in.NotebookPath} {
			if value == "" {
				continue
			}
			path := absolute(string(value), base)
			named = append(named, path)
			if r.Engine == "claude" && below(path, r.SessionRoot) {
				native[path] = waitNative
			}
		}
	}
	slices.Sort(named)
	return slices.Compact(named), native
}

// patchFiles are the files a patch in the apply_patch format names.
func patchFiles(patch, base string) []string {
	var files []string
	for _, line := range strings.Split(patch, "\n") {
		for _, header := range []string{"*** Add File: ", "*** Update File: ", "*** Delete File: ", "*** Move to: "} {
			if name, ok := strings.CutPrefix(line, header); ok {
				files = append(files, absolute(strings.TrimSpace(name), base))
			}
		}
	}
	return files
}

func absolute(path, base string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(base, path)
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// below reports path at or below dir; "" holds nothing.
func below(path, dir string) bool {
	if dir == "" {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
