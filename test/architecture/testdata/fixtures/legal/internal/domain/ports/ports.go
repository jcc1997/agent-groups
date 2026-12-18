package ports

import "fixture.example/legal/internal/domain/shared"

type Store interface {
	ID() shared.ID
}
