package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// notifyWorkChanged inserts one "work.changed" system notice for recipientID
// and wakes the notice dispatcher. It is shared by project/Playbook updates
// and later issue/work changes (T2/T3, issue 6 T2). A missing recipient or a
// nil dispatcher is a no-op.
func (a *App) notifyWorkChanged(ctx context.Context, recipientID, projectID, projectName, message string, fields []string) {
	a.notifyWorkChangedWithExtra(ctx, recipientID, projectID, projectName, message, fields, nil)
}

// notifyWorkChangedWithExtra is notifyWorkChanged plus optional payload
// fields (for example issueId/number for issue work notices).
func (a *App) notifyWorkChangedWithExtra(ctx context.Context, recipientID, projectID, projectName, message string, fields []string, extra map[string]any) {
	recipientID = strings.TrimSpace(recipientID)
	if recipientID == "" || a.store == nil {
		return
	}
	payload := map[string]any{"message": message}
	if projectID != "" {
		payload["projectId"] = projectID
	}
	if projectName != "" {
		payload["projectName"] = projectName
	}
	if len(fields) > 0 {
		payload["fields"] = fields
	}
	for k, v := range extra {
		if v != nil {
			payload[k] = v
		}
	}
	notice := shared.Notice{
		ID:        id.New("not"),
		AgentID:   recipientID,
		Kind:      "work.changed",
		Payload:   json.RawMessage(jsonString(payload)),
		Priority:  0,
		Status:    shared.NoticePending,
		CreatedAt: nowString(),
	}
	if err := a.store.InsertNotice(ctx, notice); err != nil {
		if a.log != nil {
			a.log.Warn("work changed notice insert failed", "agentId", recipientID, "error", err)
		}
		return
	}
	if a.dispatcher != nil {
		a.dispatcher.enqueueNotices(recipientID)
	}
}

func projectChangeLabel(field string) string {
	switch field {
	case "name":
		return "名字"
	case "description":
		return "描述"
	case "status":
		return "状态"
	case "repoUrl":
		return "仓库地址"
	case "defaultBranch":
		return "默认分支"
	case "nodeId":
		return "机器"
	case "directory":
		return "目录"
	case "playbook":
		return "Playbook"
	default:
		return field
	}
}

// notifyProjectChangedToCoS tells the CoS when the Boss changes a project or
// Playbook on the Boss pages/settings. Non-Boss actors do not notify.
func (a *App) notifyProjectChangedToCoS(ctx context.Context, oldProject, newProject shared.Project, fields []string) {
	if len(fields) == 0 {
		return
	}
	cos, found, err := a.store.GetAgentByRole(ctx, shared.RoleCoS)
	if err != nil || !found || cos.ID == "" {
		return
	}
	labels := make([]string, 0, len(fields))
	for _, f := range fields {
		labels = append(labels, projectChangeLabel(f))
	}
	name := newProject.Name
	if oldProject.Name != "" && oldProject.Name != newProject.Name && containsString(fields, "name") {
		name = oldProject.Name
	}
	message := "Boss 改了项目『" + name + "』的" + strings.Join(labels, "、")
	if containsString(fields, "name") && oldProject.Name != "" && oldProject.Name != newProject.Name {
		message += "（新名字：『" + newProject.Name + "』）"
	}
	a.notifyWorkChanged(ctx, cos.ID, newProject.ID, newProject.Name, message, fields)
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}
