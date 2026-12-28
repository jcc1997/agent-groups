package main

import (
	"strings"
	"testing"
)

func TestRunNodeUsageMentionsUpdate(t *testing.T) {
	if err := runNode(nil); err == nil || !strings.Contains(err.Error(), "join|run|status|update") {
		t.Fatalf("runNode(nil) error = %v, want usage mentioning update", err)
	}
	if err := runNode([]string{"bogus"}); err == nil || !strings.Contains(err.Error(), "want join|run|status|update") {
		t.Fatalf("runNode(bogus) error = %v, want unknown subcommand with update", err)
	}
}

func TestRunNodeUpdateRequiresRollbackFlag(t *testing.T) {
	if err := runNodeUpdate(nil); err == nil || !strings.Contains(err.Error(), "ag node update --rollback") {
		t.Fatalf("runNodeUpdate(nil) error = %v, want usage", err)
	}
	if err := runNodeUpdate([]string{"--rollback", "extra"}); err == nil || !strings.Contains(err.Error(), "unexpected arguments") {
		t.Fatalf("runNodeUpdate(extra) error = %v, want unexpected arguments", err)
	}
	if err := runNodeUpdate([]string{"--nope"}); err == nil {
		t.Fatal("runNodeUpdate(--nope) must fail flag parsing")
	}
}

// TestRunNodeUpdateRollbackNoPrev: without a .prev sibling the CLI reports a
// clear error and leaves the test binary untouched.
func TestRunNodeUpdateRollbackNoPrev(t *testing.T) {
	err := runNodeUpdate([]string{"--rollback"})
	if err == nil || !strings.Contains(err.Error(), "no previous node version") {
		t.Fatalf("runNodeUpdate(--rollback) error = %v, want no previous node version", err)
	}
}
