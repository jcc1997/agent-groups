package app

import "context"

// decisionEvent is one SSE event staged by a request-decision handler while
// the decision transaction is still open. Events are only published after the
// transaction commits successfully.
type decisionEvent struct {
	typ     string
	payload map[string]any
}

type decisionEventCollector struct {
	events []decisionEvent
}

type decisionEventCollectorKey struct{}

func withDecisionEventCollector(ctx context.Context) (context.Context, *decisionEventCollector) {
	collector := &decisionEventCollector{}
	return context.WithValue(ctx, decisionEventCollectorKey{}, collector), collector
}

func stageDecisionEvent(ctx context.Context, typ string, payload map[string]any) {
	collector, _ := ctx.Value(decisionEventCollectorKey{}).(*decisionEventCollector)
	if collector == nil {
		return
	}
	collector.events = append(collector.events, decisionEvent{typ: typ, payload: payload})
}

func (a *App) publishDecisionEvents(collector *decisionEventCollector) {
	if collector == nil {
		return
	}
	for _, event := range collector.events {
		a.publish(event.typ, event.payload)
	}
}
