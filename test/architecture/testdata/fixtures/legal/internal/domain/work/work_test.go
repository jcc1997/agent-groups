package work

import (
	"testing"

	"fixture.example/legal/internal/domain/ports"
	"fixture.example/legal/internal/domain/shared"
)

func TestDomainImportsAllowed(t *testing.T) {
	var s ports.Store
	_ = s
	_ = shared.ID("test")
}
