package work

import (
	"fixture.example/legal/internal/domain/ports"
	"fixture.example/legal/internal/domain/shared"
)

func Run(s ports.Store) shared.ID { return s.ID() }
