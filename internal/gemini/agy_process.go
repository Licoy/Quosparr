package gemini

import (
	"context"
	"os/exec"
)

// agyProcess tracks an agy subprocess and its descendant process tree (a
// non-breakaway Job Object on Windows, a process group on Unix) so timeouts,
// cancellations, and normal exits leave no orphan child processes behind.
type agyProcess struct {
	cmd     *exec.Cmd
	stopCtx func() bool
	kill    func()
}

func newAGYProcess(ctx context.Context, cmd *exec.Cmd, kill func()) *agyProcess {
	return &agyProcess{
		cmd:     cmd,
		stopCtx: context.AfterFunc(ctx, kill),
		kill:    kill,
	}
}

// Kill terminates the process and its descendants. Safe to call concurrently.
func (p *agyProcess) Kill() {
	p.kill()
}

// Wait waits for the command to exit, disarms context cancellation, and
// terminates any remaining descendants in the process tree.
func (p *agyProcess) Wait() error {
	err := p.cmd.Wait()
	p.stopCtx()
	p.kill()
	return err
}
