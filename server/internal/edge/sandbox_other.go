//go:build !linux

package edge

import (
	"errors"
	"os/exec"
)

// launch starts cmd without a network sandbox (no Landlock off Linux), so it
// refuses when the sandbox is required.
func launch(cmd *exec.Cmd, _ []uint16, require bool) (*process, error, error) {
	sbErr := errors.New("landlock is linux-only")
	if require {
		return nil, sbErr, errSandboxRequired
	}
	p := &process{cmd: cmd, done: make(chan struct{})}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	return p, sbErr, nil
}

func (p *process) kill() {
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}
