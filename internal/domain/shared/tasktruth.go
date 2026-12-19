package shared

// TaskReconcileInput is the Boss HTTP body for explicitly reconciling stale
// linked tasks (POST /api/v1/requirements/{id}/tasks/reconcile). Reason is
// required for every non-dry-run call and is written to the audit trail.
type TaskReconcileInput struct {
	Reason string `json:"reason"`
	DryRun bool   `json:"dryRun,omitempty"`
}

// TaskReconcileChange is one task status transition performed (or planned, for
// dryRun) by an explicit reconciliation.
type TaskReconcileChange struct {
	TaskID string `json:"taskId"`
	Title  string `json:"title,omitempty"`
	From   string `json:"from"`
	To     string `json:"to"`
	Reason string `json:"reason"`
}

// TaskReconcileResult is returned by the explicit audited cleanup path. The
// requirement/tasks carry the derived task-truth flags after the change.
type TaskReconcileResult struct {
	Requirement Requirement           `json:"requirement"`
	Tasks       []Task                `json:"tasks"`
	Changed     []TaskReconcileChange `json:"changed"`
	DryRun      bool                  `json:"dryRun,omitempty"`
}
