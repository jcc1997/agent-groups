package app

import "agent-groups/internal/domain/shared"

func (e *m7Env) messagePage(roomID string) shared.MessagePage {
	e.t.Helper()
	page, err := e.app.ListMessagesPage(e.ctx, roomID, "", 0, 100)
	if err != nil {
		e.t.Fatalf("ListMessagesPage %s: %v", roomID, err)
	}
	return page
}
