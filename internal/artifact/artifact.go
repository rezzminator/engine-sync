package artifact

import "io/fs"

type Kind uint8

const (
	File Kind = iota
	Link
	Region
)

type Syntax uint8

const (
	Markdown Syntax = iota
	TOML
	JSONC
	YAMLFront
)

type Root struct {
	// File declares the root is one file, its own single entry.
	File           bool
	ValidateOnly   bool
	InspectForeign bool
	Suffix         string
	Boundary       string
	Path           string
	SourceRoots    []string
}
type SourceLink struct {
	Path, Target, Prefix string
	// Reason, when set, is why the output is kept: its source built.
	Reason string
	// Except are longer prefixes a Prefix reservation never takes.
	Except []string
}
type Artifact struct {
	NativeMode string
	Merge      func([]byte) ([]byte, []string, []string)
	// KeptReason names the reason a failed Merge keeps the output when one of
	// its problems is that reason's own; "" for a problem that is not.
	KeptReason    func(problem string) string
	OptionalEmpty bool
	Kept          *SourceLink
	Path          string
	Kind          Kind
	Content       []byte
	Target        string
	Mode          fs.FileMode
	Source        string
	Syntax        Syntax
}
