//go:build !linux

package edge

import (
	"errors"
	"os/exec"
)

// launch starts cmd without a network sandbox (no Landlock off Linux).
func launch(cmd *exec.Cmd, _ []uint16) (*process, error, error) {
	p := &process{cmd: cmd, done: make(chan struct{})}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	return p, errors.New("landlock is linux-only"), nil
}

func (p *process) kill() {
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}
