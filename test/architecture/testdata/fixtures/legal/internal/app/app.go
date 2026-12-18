package app

import (
	"fixture.example/legal/internal/domain/ports"
	"fixture.example/legal/internal/domain/shared"
	"fixture.example/legal/internal/runtime"
)

type App struct {
	Store   ports.Store
	Runtime runtime.Port
	Ready   runtime.EventType
	Spec    runtime.AgentSpec
}

func (a *App) ID() shared.ID { return a.Store.ID() }
