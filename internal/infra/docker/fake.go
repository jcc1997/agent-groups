package docker

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"agent-groups/internal/domain/ports"
)

// Fake is a deterministic in-process docker runner for tests and E2E
// (AG_FAKE_DOCKER=1). It never touches real docker.
type Fake struct {
	mu         sync.Mutex
	builds     []ports.DockerBuildRequest
	containers map[string]string // dockerID -> our container id
	status     map[string]string // dockerID -> created|running|stopped|removed
	execs      []ports.DockerExecRequest
	runs       []ports.DockerRunRequest
	nextID     int
}

// NewFake returns a fake docker runner.
func NewFake() *Fake {
	return &Fake{containers: map[string]string{}, status: map[string]string{}}
}

// Available is always true for the fake.
func (f *Fake) Available(context.Context) bool { return true }

// Build succeeds after a short delay; tags containing "fail" are forced to fail.
func (f *Fake) Build(ctx context.Context, req ports.DockerBuildRequest) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(20 * time.Millisecond):
	}
	f.mu.Lock()
	f.builds = append(f.builds, req)
	f.mu.Unlock()
	if strings.Contains(req.Tag, "fail") {
		return fmt.Errorf("docker build failed (exit 1): fake docker build failed for %s\nStep 1/2 : FROM scratch\nDockerfile not found: %s", req.Tag, req.Dockerfile)
	}
	return nil
}

// Run records a fake container id.
func (f *Fake) Run(_ context.Context, req ports.DockerRunRequest) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	f.runs = append(f.runs, req)
	id := fmt.Sprintf("fake-ctr-%d", f.nextID)
	f.containers[id] = req.ContainerID
	f.status[id] = "created"
	return id, nil
}

// Start marks the container running.
func (f *Fake) Start(_ context.Context, dockerID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.containers[dockerID]; !ok {
		return fmt.Errorf("fake docker: container %s not found", dockerID)
	}
	f.status[dockerID] = "running"
	return nil
}

// Stop marks the container stopped.
func (f *Fake) Stop(_ context.Context, dockerID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.containers[dockerID]; !ok {
		return fmt.Errorf("fake docker: container %s not found", dockerID)
	}
	f.status[dockerID] = "stopped"
	return nil
}

// Remove marks the container removed.
func (f *Fake) Remove(_ context.Context, dockerID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.containers, dockerID)
	f.status[dockerID] = "removed"
	return nil
}

// Exec returns a deterministic output after a short delay.
func (f *Fake) Exec(ctx context.Context, req ports.DockerExecRequest) (ports.DockerExecResult, error) {
	select {
	case <-ctx.Done():
		return ports.DockerExecResult{ExitCode: -1, Output: "context canceled"}, ctx.Err()
	case <-time.After(10 * time.Millisecond):
	}
	f.mu.Lock()
	f.execs = append(f.execs, req)
	f.mu.Unlock()
	if strings.Contains(req.Command, "exit1") {
		return ports.DockerExecResult{ExitCode: 1, Output: "fake exec failed: " + req.Command}, nil
	}
	return ports.DockerExecResult{ExitCode: 0, Output: "fake exec output: " + req.Command}, nil
}

// Logs returns deterministic container log lines.
func (f *Fake) Logs(_ context.Context, dockerID string, tail int) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.containers[dockerID]; !ok {
		return nil, fmt.Errorf("fake docker: container %s not found", dockerID)
	}
	lines := []string{"fake container log line 1", "fake container log line 2"}
	if tail > 0 && len(lines) > tail {
		lines = lines[len(lines)-tail:]
	}
	return lines, nil
}

// Runs returns recorded docker create requests (mounts/clone/ports assertions).
func (f *Fake) Runs() []ports.DockerRunRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]ports.DockerRunRequest, len(f.runs))
	copy(out, f.runs)
	return out
}

// Builds returns recorded docker build requests (tests).
func (f *Fake) Builds() []ports.DockerBuildRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]ports.DockerBuildRequest, len(f.builds))
	copy(out, f.builds)
	return out
}

// BuildCount returns the number of builds started (tests).
func (f *Fake) BuildCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.builds)
}

var _ ports.DockerRunner = (*Fake)(nil)
