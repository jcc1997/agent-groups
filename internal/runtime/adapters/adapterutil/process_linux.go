//go:build linux

package adapterutil

import (
	"os/exec"
	"syscall"
)

// ConfigureAgentProcess puts an agent CLI in its own process group and, on
// Linux, asks the kernel to SIGKILL it if the spawning Node process dies
// abruptly (Pdeathsig). Without this, a killed Node leaves the agent CLI
// running as an orphan holding workspace files/ports.
func ConfigureAgentProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}
