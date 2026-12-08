//go:build !windows

package gemini

import (
	"context"
	"os/exec"
	"sync"
	"syscall"
)

// startAGYProcess places cmd in its own process group so timeouts,
// cancellations, and completion can signal the whole process tree.
func startAGYProcess(ctx context.Context, cmd *exec.Cmd) (*agyProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pid := cmd.Process.Pid
	var once sync.Once
	kill := func() {
		once.Do(func() {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		})
	}
	return newAGYProcess(ctx, cmd, kill), nil
}
