package ruledelivery

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

// payload is the hook JSON of Claude Code and Codex, which share it; the
// OpenCode plugin file and the omp extension send the same shape.
type payload struct {
	SessionID  string `json:"session_id"`
	Event      string `json:"hook_event_name"`
	CWD        string `json:"cwd"`
	AgentID    string `json:"agent_id"`
	AgentType  string `json:"agent_type"`
	Transcript string `json:"transcript_path"`
	Source     string `json:"source"`
	// SessionRoot is the session's project directory, sent by OpenCode and omp.
	SessionRoot string          `json:"session_root"`
	FilePath    string          `json:"file_path"`
	ToolName    string          `json:"tool_name"`
	ToolUseID   string          `json:"tool_use_id"`
	ToolInput   toolInput       `json:"tool_input"`
	Response    json.RawMessage `json:"tool_response"`
}

// toolInput holds every field a tool names a file or a command in.
type toolInput struct {
	Command      text `json:"command"`
	Workdir      text `json:"workdir"`
	FilePath     text `json:"file_path"`
	FilePathCase text `json:"filePath"`
	NotebookPath text `json:"notebook_path"`
	Path         text `json:"path"`
	PatchText    text `json:"patchText"`
	Input        text `json:"input"`
	Code         text `json:"code"`
}

// text is a string field; a tool of another shape reads as empty, never as a
// payload that cannot be decoded.
type text string

func (t *text) UnmarshalJSON(raw []byte) error {
	var value string
	if json.Unmarshal(raw, &value) == nil {
		*t = text(value)
	}
	return nil
}

func (i *toolInput) UnmarshalJSON(raw []byte) error {
	type fields toolInput
	var value fields
	if json.Unmarshal(raw, &value) == nil {
		*i = toolInput(value)
	}
	return nil
}

// context names the agent context the call belongs to. Codex keeps one
// transcript for each thread, named in every event of that thread.
func (p payload) context(engine string) string {
	switch {
	case engine == "codex" && p.Transcript != "":
		return filepath.Base(p.Transcript)
	case p.AgentID != "":
		return p.AgentID
	}
	return "main"
}

// loop is the name `visible-to:` knows the agent by; "" when the engine names
// a sub-agent without its type.
func (p payload) loop() string {
	if p.AgentID == "" {
		return "main"
	}
	return p.AgentType
}

// silent reports a shell call that printed nothing.
func (p payload) silent() bool {
	var response struct {
		Stdout *string `json:"stdout"`
	}
	return json.Unmarshal(p.Response, &response) == nil && response.Stdout != nil && strings.TrimSpace(*response.Stdout) == ""
}
