package app

import (
	"testing"

	"agent-groups/internal/runtime"
)

func TestClassifyLastErrorKindInitTimeout(t *testing.T) {
	if got := classifyLastErrorKind(runtime.CodeRuntimeInitTimeout); got != "init_timeout" {
		t.Fatalf("classifyLastErrorKind(%q) = %q, want init_timeout", runtime.CodeRuntimeInitTimeout, got)
	}
	if got := classifyLastErrorKind(" runtime_init_timeout "); got != "init_timeout" {
		t.Fatalf("classifyLastErrorKind(lowercase init timeout) = %q, want init_timeout", got)
	}
}
