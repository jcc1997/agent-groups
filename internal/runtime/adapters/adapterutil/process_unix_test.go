//go:build unix && !linux

package adapterutil

import (
	"os/exec"
	"testing"
)

func TestConfigureAgentProcessUsesProcessGroup(t *testing.T) {
	cmd := exec.Command("true")
	ConfigureAgentProcess(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid {
		t.Fatalf("SysProcAttr = %+v, want Setpgid=true", cmd.SysProcAttr)
	}
}
