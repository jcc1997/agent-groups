//go:build unix && !linux

package main

import (
	"os"
	"syscall"
)

// localNodeSysProcAttr puts the local Node in its own process group so a
// timeout escalation can signal the whole group. Non-Linux unix has no
// Pdeathsig; orphan cleanup relies on the Node's SIGTERM handler and on Linux
// deployments.
func localNodeSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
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
