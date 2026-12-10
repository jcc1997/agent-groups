// Package docker implements the container/image execution port with the local
// docker CLI (D3 §2.3, D4 workspace tables). A deterministic fake is provided
// for tests and E2E (AG_FAKE_DOCKER=1).
package docker

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"agent-groups/internal/domain/ports"
)

// Runner shells out to the docker CLI.
type Runner struct {
	bin string
}

// New returns a docker-CLI runner.
func New() *Runner { return &Runner{bin: "docker"} }

// Available reports whether docker is installed and the daemon responds.
func (r *Runner) Available(ctx context.Context) bool {
	path, err := exec.LookPath(r.bin)
	if err != nil {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return exec.CommandContext(cctx, path, "version", "--format", "{{.Server.Version}}").Run() == nil
}

func (r *Runner) run(ctx context.Context, args ...string) (string, int, error) {
	cmd := exec.CommandContext(ctx, r.bin, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	code := 0
	if err != nil {
		code = -1
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		}
	}
	return out.String(), code, err
}

// Build builds one image (`docker build -t tag -f dockerfile context`).
func (r *Runner) Build(ctx context.Context, req ports.DockerBuildRequest) error {
	dockerfile := req.Dockerfile
	if dockerfile == "" {
		dockerfile = "Dockerfile"
	}
	contextPath := req.ContextPath
	if contextPath == "" {
		contextPath = "."
	}
	out, code, err := r.run(ctx, "build", "-t", req.Tag, "-f", dockerfile, contextPath)
	if err != nil {
		return fmt.Errorf("docker build failed (exit %d): %w\n%s", code, err, tailOutput(out))
	}
	return nil
}

// tailOutput keeps the last ~16KB of docker build output for diagnostics.
func tailOutput(out string) string {
	const max = 16 * 1024
	out = strings.TrimSpace(out)
	if len(out) > max {
		return out[len(out)-max:]
	}
	return out
}

// Run creates one container (not started). mode=mount bind-mounts the project
// repo into /workspace; mode=clone copies it into the container (docker cp).
func (r *Runner) Run(ctx context.Context, req ports.DockerRunRequest) (string, error) {
	for _, m := range req.Mounts {
		host := strings.SplitN(m, ":", 2)[0]
		if _, err := os.Stat(host); err != nil {
			return "", fmt.Errorf("mount source missing %s: %w", host, err)
		}
	}
	args := []string{"create"}
	if req.Name != "" {
		args = append(args, "--name", req.Name)
	}
	for _, p := range req.Ports {
		args = append(args, "-p", p)
	}
	for _, m := range req.Mounts {
		args = append(args, "-v", m)
	}
	args = append(args, req.ImageRef, "sleep", "infinity")
	out, _, err := r.run(ctx, args...)
	if err != nil {
		return "", fmt.Errorf("docker create: %w: %s", err, strings.TrimSpace(out))
	}
	dockerID := strings.TrimSpace(out)
	if req.CloneFrom != "" {
		// Clone semantics: populate /workspace inside the container so it is
		// self-contained (D3 §2.1 container_create mode=clone).
		if _, err := os.Stat(req.CloneFrom); err != nil {
			_, _, _ = r.run(ctx, "rm", "-f", dockerID)
			return "", fmt.Errorf("clone source missing %s: %w", req.CloneFrom, err)
		}
		if _, _, err := r.run(ctx, "cp", req.CloneFrom+"/.", dockerID+":/workspace"); err != nil {
			_, _, _ = r.run(ctx, "rm", "-f", dockerID)
			return "", fmt.Errorf("docker cp clone into container: %w", err)
		}
	}
	return dockerID, nil
}

// Start starts a container.
func (r *Runner) Start(ctx context.Context, dockerID string) error {
	_, _, err := r.run(ctx, "start", dockerID)
	return err
}

// Stop stops a container.
func (r *Runner) Stop(ctx context.Context, dockerID string) error {
	_, _, err := r.run(ctx, "stop", dockerID)
	return err
}

// Remove removes a container.
func (r *Runner) Remove(ctx context.Context, dockerID string) error {
	_, _, err := r.run(ctx, "rm", "-f", dockerID)
	return err
}

// Exec runs a command inside a container and captures exit code + output.
func (r *Runner) Exec(ctx context.Context, req ports.DockerExecRequest) (ports.DockerExecResult, error) {
	args := []string{"exec", req.ContainerID, "sh", "-c", req.Command}
	out, code, err := r.run(ctx, args...)
	result := ports.DockerExecResult{ExitCode: code, Output: out}
	if err != nil {
		return result, fmt.Errorf("docker exec: %w", err)
	}
	return result, nil
}

// Logs returns the last tail lines of container logs.
func (r *Runner) Logs(ctx context.Context, dockerID string, tail int) ([]string, error) {
	if tail <= 0 {
		tail = 200
	}
	out, _, err := r.run(ctx, "logs", "--tail", strconv.Itoa(tail), dockerID)
	if err != nil {
		return nil, err
	}
	return splitLines(out), nil
}

func splitLines(s string) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return []string{}
	}
	return strings.Split(s, "\n")
}

var _ ports.DockerRunner = (*Runner)(nil)
