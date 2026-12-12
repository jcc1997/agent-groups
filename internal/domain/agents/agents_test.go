package agents

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestValidateCreateNameOptional(t *testing.T) {
	base := shared.CreateAgentInput{Runtime: shared.RuntimeDSH}
	if err := ValidateCreate(base); err != nil {
		t.Fatalf("name must be optional: %v", err)
	}
	withBlank := base
	withBlank.Name = "   "
	if err := ValidateCreate(withBlank); err != nil {
		t.Fatalf("blank name must be treated as omitted: %v", err)
	}
	explicit := base
	explicit.Name = "周"
	if err := ValidateCreate(explicit); err != nil {
		t.Fatalf("explicit name rejected: %v", err)
	}
	tooLong := base
	tooLong.Name = strings.Repeat("x", NameMaxLen+1)
	if err := ValidateCreate(tooLong); err == nil {
		t.Fatalf("oversized name must be rejected")
	}
}
