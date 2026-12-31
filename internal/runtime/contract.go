package runtime

import "context"

// Compile-time assertions: the real in-process implementation and the legacy
// adapter both satisfy the contract.
var (
	_ AgentRuntime = (*Manager)(nil)
	_ AgentRuntime = (*portAgentRuntime)(nil)
)

// portAgentRuntime adapts a legacy runtime.Port to AgentRuntime. Optional
// extensions that a test fake or an old implementation happens to provide are
// still honored in the same priority order the app used to probe.
type portAgentRuntime struct {
	port Port
}

func (a *portAgentRuntime) Spawn(ctx context.Context, spec AgentSpec) error {
	return a.port.Spawn(ctx, spec)
}

func (a *portAgentRuntime) Send(ctx context.Context, agentID, text string, mode Mode) (Mode, error) {
	return a.port.Send(ctx, agentID, text, mode)
}

func (a *portAgentRuntime) Cancel(ctx context.Context, agentID string) error {
	return a.port.Cancel(ctx, agentID)
}

func (a *portAgentRuntime) Stop(ctx context.Context, agentID string) error {
	return a.port.Stop(ctx, agentID)
}

func (a *portAgentRuntime) Events() <-chan Event {
	return a.port.Events()
}

// SendWithSeqResult preserves the legacy send selection chain:
// SendWithSeqResult -> SendWithSeq -> SendWithRequestIDResult ->
// SendWithRequestID -> Send. An empty Applied on success is normalized to the
// requested mode, exactly as the old call site did.
func (a *portAgentRuntime) SendWithSeqResult(ctx context.Context, agentID, text string, mode Mode, requestID string, seq int64) (DeliveryResult, error) {
	if sender, ok := a.port.(interface {
		SendWithSeqResult(ctx context.Context, agentID, text string, mode Mode, requestID string, seq int64) (DeliveryResult, error)
	}); ok {
		res, err := sender.SendWithSeqResult(ctx, agentID, text, mode, requestID, seq)
		if err == nil && res.Applied == "" {
			res.Applied = mode
		}
		return res, err
	}
	if sender, ok := a.port.(interface {
		SendWithSeq(ctx context.Context, agentID, text string, mode Mode, requestID string, seq int64) (Mode, error)
	}); ok {
		applied, err := sender.SendWithSeq(ctx, agentID, text, mode, requestID, seq)
		if err == nil && applied == "" {
			applied = mode
		}
		return DeliveryResult{Applied: applied}, err
	}
	if sender, ok := a.port.(interface {
		SendWithRequestIDResult(ctx context.Context, agentID, text string, mode Mode, requestID string) (DeliveryResult, error)
	}); ok {
		res, err := sender.SendWithRequestIDResult(ctx, agentID, text, mode, requestID)
		if err == nil && res.Applied == "" {
			res.Applied = mode
		}
		return res, err
	}
	if sender, ok := a.port.(interface {
		SendWithRequestID(ctx context.Context, agentID, text string, mode Mode, requestID string) (Mode, error)
	}); ok {
		applied, err := sender.SendWithRequestID(ctx, agentID, text, mode, requestID)
		if err == nil && applied == "" {
			applied = mode
		}
		return DeliveryResult{Applied: applied}, err
	}
	applied, err := a.port.Send(ctx, agentID, text, mode)
	if err == nil && applied == "" {
		applied = mode
	}
	return DeliveryResult{Applied: applied}, err
}

func (a *portAgentRuntime) ActiveTurn(agentID string) (bool, bool) {
	if reporter, ok := a.port.(interface {
		ActiveTurn(agentID string) (active bool, known bool)
	}); ok {
		return reporter.ActiveTurn(agentID)
	}
	return false, false
}

func (a *portAgentRuntime) ActiveTurnInfo(agentID string) (bool, string, bool) {
	if reporter, ok := a.port.(interface {
		ActiveTurnInfo(agentID string) (active bool, turnID string, known bool)
	}); ok {
		return reporter.ActiveTurnInfo(agentID)
	}
	return false, "", false
}

func (a *portAgentRuntime) UnknownActiveTurnFallsBackToDB() bool { return true }

func (a *portAgentRuntime) State(agentID string) (State, error) {
	if reporter, ok := a.port.(interface {
		State(agentID string) (State, error)
	}); ok {
		return reporter.State(agentID)
	}
	return "", ErrUnsupported
}

func (a *portAgentRuntime) CachedDelivery(agentID, requestID string) (DeliveryResult, bool) {
	if reporter, ok := a.port.(interface {
		CachedDelivery(agentID, requestID string) (DeliveryResult, bool)
	}); ok {
		return reporter.CachedDelivery(agentID, requestID)
	}
	return DeliveryResult{}, false
}

func (a *portAgentRuntime) PersistToolOutput(ctx context.Context, agentID, tool, data string) (ToolOutput, error) {
	if writer, ok := a.port.(interface {
		PersistToolOutput(ctx context.Context, agentID, tool, data string) (ToolOutput, error)
	}); ok {
		return writer.PersistToolOutput(ctx, agentID, tool, data)
	}
	return ToolOutput{}, ErrUnsupported
}

func (a *portAgentRuntime) CancelTurn(ctx context.Context, agentID, expectedTurnID string) (bool, error) {
	if canceller, ok := a.port.(interface {
		CancelTurn(ctx context.Context, agentID, expectedTurnID string) (bool, error)
	}); ok {
		return canceller.CancelTurn(ctx, agentID, expectedTurnID)
	}
	return false, ErrUnsupported
}

func (a *portAgentRuntime) CancelWithToken(ctx context.Context, agentID, expectedTurnToken string) error {
	if canceller, ok := a.port.(interface {
		CancelWithToken(ctx context.Context, agentID, expectedTurnToken string) error
	}); ok {
		return canceller.CancelWithToken(ctx, agentID, expectedTurnToken)
	}
	return ErrUnsupported
}

func (a *portAgentRuntime) Compact(ctx context.Context, agentID string) error {
	if compactor, ok := a.port.(interface {
		Compact(ctx context.Context, agentID string) error
	}); ok {
		return compactor.Compact(ctx, agentID)
	}
	return ErrUnsupported
}

func (a *portAgentRuntime) SessionID(agentID string) string {
	if provider, ok := a.port.(interface {
		SessionID(agentID string) string
	}); ok {
		return provider.SessionID(agentID)
	}
	return ""
}

func (a *portAgentRuntime) RuntimeVersion(agentID string) string {
	if provider, ok := a.port.(interface {
		RuntimeVersion(agentID string) string
	}); ok {
		return provider.RuntimeVersion(agentID)
	}
	return ""
}

func (a *portAgentRuntime) ForgetSession(agentID string) {
	if forgetter, ok := a.port.(interface {
		ForgetSession(agentID string)
	}); ok {
		forgetter.ForgetSession(agentID)
	}
}
