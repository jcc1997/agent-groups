package autogit

import "os/exec"

type Committer struct{}

func (Committer) Run() error {
	return exec.Command("git", "status").Run()
}
