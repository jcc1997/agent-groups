//go:build unix

package lock

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDataDirLockExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".lock")
	first, err := Acquire(path)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if _, err := Acquire(path); err == nil || !strings.Contains(err.Error(), "already using") {
		t.Fatalf("second acquire: want actionable error, got %v", err)
	}
	first.Release()
	third, err := Acquire(path)
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	third.Release()
	third.Release() // idempotent
}
