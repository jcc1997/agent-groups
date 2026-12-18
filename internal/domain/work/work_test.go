package work

import (
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestProjectActorCanEdit pins D3 §13.5: leaders and the secretary are
// project-class actors (they may edit work objects regardless of owner), while
// niuma only edits what it owns and other roles are not project actors.
func TestProjectActorCanEdit(t *testing.T) {
	for _, role := range []string{shared.RoleLeader, shared.RoleSecretary} {
		if !IsProjectActor(role) {
			t.Fatalf("IsProjectActor(%q) = false, want true", role)
		}
		if !CanEdit(role, "actor", "someone-else") {
			t.Fatalf("CanEdit(%q, another owner) = false, want true", role)
		}
	}
	for _, role := range []string{shared.RoleNiuma, shared.RoleBoss, ""} {
		if IsProjectActor(role) {
			t.Fatalf("IsProjectActor(%q) = true, want false", role)
		}
	}
	if !CanEdit(shared.RoleNiuma, "worker-1", "worker-1") {
		t.Fatal("CanEdit(niuma, own object) = false, want true")
	}
	if CanEdit(shared.RoleNiuma, "worker-1", "worker-2") {
		t.Fatal("CanEdit(niuma, other's object) = true, want false")
	}
}
