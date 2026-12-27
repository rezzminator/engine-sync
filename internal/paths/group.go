package paths

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Group is a started program in a process group of its own, spoken to on its
// standard streams.
type Group struct {
	Stdin     io.Writer
	Stdout    io.Reader
	cmd       *exec.Cmd
	complaint bytes.Buffer
}

// StartGroup starts program in dir, env added to this process's environment.
// The program may be a shim whose child holds the pipes, so the whole group
// ends together: at Stop, or when ctx is done, which also ends a read of
// Stdout that a child outside the group would keep waiting.
func StartGroup(ctx context.Context, dir string, env []string, program string, args ...string) (*Group, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	group := &Group{cmd: cmd}
	cmd.Stderr = &group.complaint
	// Only a child that left the group still holds a pipe once it is killed:
	// this long after, exec closes this side of every pipe, Stdout's too.
	cmd.WaitDelay = 100 * time.Millisecond
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open its input: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("open its output: %w", err)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	group.Stdin, group.Stdout = stdin, stdout
	return group, nil
}

// Stop kills the group and reaps the program. It is killed while unreaped, so
// the group's id is still its own; how it then ends says nothing about what it
// answered.
func (g *Group) Stop() {
	_ = g.cmd.Cancel()
	_ = g.cmd.Wait()
}

// Complaint is what the program wrote to standard error; read it after Stop.
func (g *Group) Complaint() string { return g.complaint.String() }
