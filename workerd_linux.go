package main

import (
	"os/exec"
	"syscall"
)

// killWithParent makes the kernel SIGKILL workerd if hoard dies, so a crashed
// hoard never leaves an orphaned runtime holding the port.
func killWithParent(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
