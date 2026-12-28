//go:build unix && !linux

package main

import "testing"

func TestLocalNodeSysProcAttrUsesGroup(t *testing.T) {
	attr := localNodeSysProcAttr()
	if attr == nil || !attr.Setpgid {
		t.Fatalf("localNodeSysProcAttr = %+v, want Setpgid=true", attr)
	}
}
