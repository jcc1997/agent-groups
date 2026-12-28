//go:build unix && !linux

package adapterutil

import (
	"os/exec"
	"syscall"
)

// ConfigureAgentProcess puts an agent CLI in its own process group so the
// driver can signal its whole process tree. Non-Linux unix has no Pdeathsig;
// orphan cleanup relies on Node's graceful SIGTERM path.
func ConfigureAgentProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
