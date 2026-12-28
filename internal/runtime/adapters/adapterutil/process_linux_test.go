//go:build linux

package adapterutil

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestConfigureAgentProcessUsesProcessGroupAndPdeathsig(t *testing.T) {
	cmd := exec.Command("true")
	ConfigureAgentProcess(cmd)
	if cmd.SysProcAttr == nil {
		t.Fatalf("SysProcAttr is nil")
	}
	if !cmd.SysProcAttr.Setpgid {
		t.Fatalf("Setpgid = false, want true")
	}
	if cmd.SysProcAttr.Pdeathsig != syscall.SIGKILL {
		t.Fatalf("Pdeathsig = %v, want SIGKILL", cmd.SysProcAttr.Pdeathsig)
	}
}
