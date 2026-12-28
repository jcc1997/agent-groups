//go:build linux

package main

import (
	"os"
	"syscall"
)

// localNodeSysProcAttr puts the local Node in its own process group (so a
// timeout escalation can signal the whole group) and asks Linux to send
// SIGTERM to it if the Hub process dies abruptly (Pdeathsig). SIGTERM lets the
// Node's own signal handler stop its agent runtimes before exiting.
func localNodeSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
}

func signalLocalNode(proc *os.Process) error {
	return proc.Signal(syscall.SIGTERM)
}

func killLocalNode(proc *os.Process) {
	if proc == nil {
		return
	}
	if pid := proc.Pid; pid > 0 {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
	_ = proc.Kill()
}
