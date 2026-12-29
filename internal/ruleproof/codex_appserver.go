package ruleproof

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/rezzminator/engine-sync/internal/paths"
)

// askLimit bounds one question to Codex: a check runs at the end of a turn.
const askLimit = 5 * time.Second

// codexHook is one hook as Codex's `hooks/list` answers it.
type codexHook struct {
	Key         string `json:"key"`
	Command     string `json:"command"`
	Enabled     bool   `json:"enabled"`
	TrustStatus string `json:"trustStatus"`
	CurrentHash string `json:"currentHash"`
}

// askCodex asks `codex app-server`, JSON lines on stdio, which hooks it has in
// codexHome and whether it trusts each. The question runs no turn.
func (i Install) askCodex(codexHome string) ([]codexHook, error) {
	program := i.onPath("codex")
	if program == "" {
		return nil, errors.New("codex is not on PATH")
	}
	limit := i.AskLimit
	if limit == 0 {
		limit = askLimit
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	// Plugins off: their sync at start would clone into this home, and the
	// group's end would leave the half clone behind.
	server, err := paths.StartGroup(ctx, codexHome, []string{"CODEX_HOME=" + codexHome}, program, "app-server", "--disable", "plugins")
	if err != nil {
		return nil, fmt.Errorf("start codex app-server: %w", err)
	}
	params, err := json.Marshal(map[string]any{"cwds": []string{codexHome}})
	if err != nil {
		server.Stop()
		return nil, fmt.Errorf("ask codex app-server: %w", err)
	}
	// A server gone before it read this shows below as one that never answered.
	_, _ = fmt.Fprintf(server.Stdin, `{"id":0,"method":"initialize","params":{"clientInfo":{"name":"engine-sync","version":"1"}}}
{"method":"initialized"}
{"id":1,"method":"hooks/list","params":%s}
`, params)
	hooks, answered, err := readHooksList(server.Stdout)
	timedOut := ctx.Err() != nil
	server.Stop()
	switch {
	case answered:
		return hooks, err
	case timedOut:
		return nil, fmt.Errorf("codex app-server did not answer within %s", limit)
	}
	said, _, _ := strings.Cut(strings.TrimSpace(server.Complaint()), "\n")
	if said != "" {
		said = ": " + said
	}
	if err != nil {
		return nil, fmt.Errorf("read codex app-server: %w%s", err, said)
	}
	return nil, fmt.Errorf("codex app-server ended without an answer%s", said)
}

// readHooksList reads lines up to the answer to the question, or to an error
// Codex gives instead; answered is false when neither came.
func readHooksList(stdout io.Reader) (hooks []codexHook, answered bool, err error) {
	lines := bufio.NewScanner(stdout)
	lines.Buffer(nil, 1<<22)
	for lines.Scan() {
		var line struct {
			ID     *int            `json:"id"`
			Error  json.RawMessage `json:"error"`
			Result *struct {
				Data []struct {
					Hooks []codexHook `json:"hooks"`
				} `json:"data"`
			} `json:"result"`
		}
		if err := json.Unmarshal(lines.Bytes(), &line); err != nil {
			return nil, true, fmt.Errorf("codex app-server answered what is not JSON: %w", err)
		}
		if len(line.Error) != 0 && string(line.Error) != "null" {
			return nil, true, fmt.Errorf("codex app-server refused: %s", line.Error)
		}
		if line.ID == nil || *line.ID != 1 {
			continue
		}
		if line.Result == nil {
			return nil, true, errors.New("codex app-server answered without a result")
		}
		for _, group := range line.Result.Data {
			hooks = append(hooks, group.Hooks...)
		}
		return hooks, true, nil
	}
	return nil, false, lines.Err()
}
