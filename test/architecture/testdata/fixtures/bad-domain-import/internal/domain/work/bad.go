package work

import (
	_ "fixture.example/baddomain/internal/app"
	_ "fixture.example/baddomain/internal/hub"
	_ "fixture.example/baddomain/internal/infra/sqlite"
	_ "fixture.example/baddomain/internal/runtime/adapters/claude"
)

func Run() {}
