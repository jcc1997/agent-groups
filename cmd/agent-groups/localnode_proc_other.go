//go:build !unix

package main

import (
	"os"
	"syscall"
)

func localNodeSysProcAttr() *syscall.SysProcAttr { return nil }

func signalLocalNode(proc *os.Process) error { return proc.Signal(os.Interrupt) }

func killLocalNode(proc *os.Process) {
	if proc == nil {
		return
	}
	_ = proc.Kill()
}
