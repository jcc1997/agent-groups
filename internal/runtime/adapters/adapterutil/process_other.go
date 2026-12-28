//go:build !unix

package adapterutil

import "os/exec"

// ConfigureAgentProcess is a no-op on platforms without unix process groups.
func ConfigureAgentProcess(cmd *exec.Cmd) {}
