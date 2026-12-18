package detect

import "os/exec"

type Detector struct{}

func (Detector) Version() ([]byte, error) {
	return exec.Command("runtime", "--version").Output()
}
