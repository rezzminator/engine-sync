package ruledelivery

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// editHeader is the line an omp edit script names a file in: `@@:open PATH`,
// or `[PATH#TAG]`.
var editHeader = regexp.MustCompile(`(?m)^(?:@@:open[ \t]+(.+?)|\[(.+)#[0-9A-Za-z]+\])[ \t]*\r?$`)

// ompNames are the files an omp call names, and the folders of this session's
// project it looks into: each file's own, and each directory it names. omp asks
// after the call, so a file it wrote is there.
func (p payload) ompNames(r Request) (files, folders []string) {
	var looked []string
	switch strings.ToLower(p.ToolName) {
	case "bash":
		files = parseShell(string(p.ToolInput.Command)).files(p.CWD, r.Home)
	case "eval":
		// Its read() and write() are no calls of their own: every text between
		// quotes that is a file counts.
		for _, name := range strings.FieldsFunc(string(p.ToolInput.Code), func(c rune) bool { return strings.ContainsRune("\"'`\n", c) }) {
			if path := ompPath(name, p.CWD, r.Home); isFile(path) {
				files = append(files, path)
			}
		}
	default:
		in := p.ToolInput
		files = patchFiles(string(in.Input), p.CWD)
		names := []string{string(in.Path)}
		if !isFile(absolute(string(in.Path), p.CWD)) {
			names = strings.Split(string(in.Path), ";")
		}
		for _, header := range editHeader.FindAllStringSubmatch(string(in.Input), -1) {
			names = append(names, header[1]+header[2])
		}
		for _, name := range names {
			path := ompPath(strings.TrimSpace(name), p.CWD, r.Home)
			if isFile(path) {
				files = append(files, path)
			} else if path != "" {
				looked = append(looked, path)
			}
		}
	}
	slices.Sort(files)
	files = slices.Compact(files)
	for _, file := range files {
		looked = append(looked, filepath.Dir(file))
	}
	for _, folder := range looked {
		for _, spelling := range []string{folder, physical(folder)} {
			inside := filepath.Join(spelling, "x") // projectTop takes a file
			if projectTop(inside, gitRoot(spelling, r.Home), r) != "" {
				folders = append(folders, spelling)
				break
			}
		}
	}
	slices.Sort(folders)
	return files, slices.Compact(folders)
}

// ompPath is the file or directory a path field names, without its `:`
// selectors, or the directory a glob starts from; "" when it names neither: a
// URL, an exclusion, a file that is gone.
func ompPath(name, base, home string) string {
	if name == "" || name[0] == '!' || strings.Contains(name, "://") {
		return ""
	}
	if rest, ok := strings.CutPrefix(name, "~/"); ok {
		name = filepath.Join(home, rest)
	}
	path := absolute(name, base)
	for at := path; ; {
		if _, err := os.Stat(at); err == nil {
			return at
		}
		cut := strings.LastIndexByte(at, ':')
		if cut <= 0 {
			break
		}
		at = at[:cut]
	}
	if glob := strings.IndexAny(path, "*?[{"); glob > 0 {
		if dir := filepath.Dir(path[:glob] + "x"); isDirectory(dir) {
			return dir
		}
	}
	return ""
}
