package opencode

import (
	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
)

// unitTurnHost is the TurnHost used by tests that drive the shared TurnEngine
// without a server process or HTTP traffic.
type unitTurnHost struct{ a *Adapter }

func (h unitTurnHost) BeginTurn(adapterproto.Inbound) bool { return true }

func (h unitTurnHost) InjectSteer(turn *adapterutil.Turn, cmd adapterproto.Inbound) adapterutil.SteerResult {
	return h.a.injectSteer(turn, cmd)
}

func (h unitTurnHost) AbandonActiveTurn(*adapterutil.Turn) {}

func (h unitTurnHost) TurnFinished(*adapterutil.Turn) { h.a.turn = nil }

func (h unitTurnHost) Logf(string, ...any) {}

// attachUnitTurnEngine installs a TurnEngine on a for tests that construct the
// adapter directly, mirroring the production TurnEngine configuration.
func attachUnitTurnEngine(a *Adapter, mutate func(*adapterutil.TurnEngineConfig)) *adapterutil.TurnEngine {
	cfg := adapterutil.TurnEngineConfig{
		QueueLimit:                 maxQueuedSends,
		TurnTimeout:                a.turnTimeout,
		DeferTurnStart:             true,
		RequireStartedTurnForSteer: true,
		CancelHandler:              a.handleCancel,
	}
	if a.emit != nil {
		cfg.Emitter = a.emit
	}
	if mutate != nil {
		mutate(&cfg)
	}
	engine := adapterutil.NewTurnEngine(cfg)
	engine.SetHost(unitTurnHost{a: a})
	a.turns = engine
	return engine
}

// unitTurnState builds the OpenCode per-turn state for a turn started by a
// unit TurnEngine.
func unitTurnState() *turnState {
	return &turnState{toolNames: map[string]string{}, toolStarted: map[string]bool{}}
}
