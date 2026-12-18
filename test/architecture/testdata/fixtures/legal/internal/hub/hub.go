package hub

import (
	"fixture.example/legal/internal/app"
	"fixture.example/legal/internal/domain/shared"
)

func ID(a *app.App) shared.ID { return a.ID() }
