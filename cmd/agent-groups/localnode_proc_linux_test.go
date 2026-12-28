//go:build linux

package main

import (
	"syscall"
	"testing"
)

func TestLocalNodeSysProcAttrUsesGroupAndPdeathsig(t *testing.T) {
	attr := localNodeSysProcAttr()
	if attr == nil {
		t.Fatalf("localNodeSysProcAttr returned nil")
	}
	if !attr.Setpgid {
		t.Fatalf("Setpgid = false, want true")
	}
	if attr.Pdeathsig != syscall.SIGTERM {
		t.Fatalf("Pdeathsig = %v, want SIGTERM", attr.Pdeathsig)
	}
}
