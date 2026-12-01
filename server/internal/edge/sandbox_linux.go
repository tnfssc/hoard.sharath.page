//go:build linux

package edge

import (
	"fmt"
	"os/exec"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Landlock ABI bits (linux/landlock.h). Defined here so the code does not
// depend on which ones a given x/sys version exports.
const (
	landlockCreateRulesetVersion = 1
	landlockAccessNetConnectTCP  = 1 << 1
	landlockRuleNetPort          = 2
)

type landlockRulesetAttr struct {
	handledAccessFS  uint64
	handledAccessNet uint64
}

type landlockNetPortAttr struct {
	allowedAccess uint64
	port          uint64
}

// restrictThread limits the calling OS thread (and every process it forks
// afterwards) to TCP connect() on the given ports only. It needs Landlock
// ABI 4 (Linux 6.7+) and sets no_new_privs on the thread.
func restrictThread(ports []uint16) error {
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, landlockCreateRulesetVersion)
	if errno != 0 {
		return fmt.Errorf("landlock unavailable: %w", errno)
	}
	if abi < 4 {
		return fmt.Errorf("landlock ABI %d lacks network rules (need 4, Linux 6.7+)", abi)
	}
	attr := landlockRulesetAttr{handledAccessNet: landlockAccessNetConnectTCP}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return fmt.Errorf("landlock create ruleset: %w", errno)
	}
	defer unix.Close(int(fd))
	for _, p := range ports {
		rule := landlockNetPortAttr{allowedAccess: landlockAccessNetConnectTCP, port: uint64(p)}
		if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, fd, landlockRuleNetPort, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
			return fmt.Errorf("landlock add rule: %w", errno)
		}
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no_new_privs: %w", err)
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, fd, 0, 0); errno != 0 {
		return fmt.Errorf("landlock restrict self: %w", errno)
	}
	return nil
}

// launch starts cmd from a dedicated, locked OS thread that is first
// restricted by Landlock to connect only to allowPorts. When the restriction
// fails and require is set, cmd is not started and err is errSandboxRequired. The thread stays in
// cmd.Wait for the child's lifetime: Pdeathsig fires when the *thread* that
// forked the child exits, and a locked thread is destroyed (never reused)
// when its goroutine returns, so the restriction never leaks into Go.
func launch(cmd *exec.Cmd, allowPorts []uint16, require bool) (*process, error, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL, Setpgid: true}
	p := &process{cmd: cmd, done: make(chan struct{})}
	type result struct{ start, sandbox error }
	started := make(chan result, 1)
	go func() {
		runtime.LockOSThread() // intentionally never unlocked
		sbErr := restrictThread(allowPorts)
		if sbErr != nil && require {
			started <- result{errSandboxRequired, sbErr}
			close(p.done)
			return
		}
		if err := cmd.Start(); err != nil {
			started <- result{err, sbErr}
			close(p.done)
			return
		}
		started <- result{nil, sbErr}
		p.err = cmd.Wait()
		close(p.done)
	}()
	res := <-started
	if res.start != nil {
		return nil, res.sandbox, res.start
	}
	return p, res.sandbox, nil
}

// kill stops the child and anything it spawned.
func (p *process) kill() {
	if p.cmd.Process != nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		_ = p.cmd.Process.Kill()
	}
}
