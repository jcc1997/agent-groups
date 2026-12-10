//go:build unix

// Package lock provides the single-instance data-directory lock (D1 §5.2).
package lock

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// FileLock is the exclusive advisory lock on <data>/.lock.
type FileLock struct {
	f    *os.File
	path string
}

// Acquire takes an exclusive non-blocking flock on path (created 0600). It
// returns an actionable error when another hub already holds the lock.
func Acquire(path string) (*FileLock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create lock dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("another agent-groups hub is already using this data directory (%s): %w", path, err)
	}
	return &FileLock{f: f, path: path}, nil
}

// Release unlocks and closes the lock file (idempotent).
func (l *FileLock) Release() {
	if l == nil || l.f == nil {
		return
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}

// Path returns the lock file path.
func (l *FileLock) Path() string { return l.path }
