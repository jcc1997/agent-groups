package sqlite

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

func TestDeleteUnstartedNiuma(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	store := db.NewStore()

	now := "2026-12-28T00:00:00Z"
	mk := func(id, role, status string) shared.Agent {
		t.Helper()
		a := shared.Agent{ID: id, Role: role, Name: id, Status: status, Runtime: shared.RuntimeFake,
			CreatedAt: now, UpdatedAt: now}
		if err := store.CreateAgent(ctx, a, `{"runtime":"fake"}`); err != nil {
			t.Fatalf("CreateAgent %s: %v", id, err)
		}
		return a
	}
	mk("leader-1", shared.RoleLeader, shared.AgentIdle)
	mk("niuma-created", shared.RoleNiuma, shared.AgentCreated)
	mk("niuma-idle", shared.RoleNiuma, shared.AgentIdle)

	room := shared.Room{ID: "room-office", Kind: shared.RoomOffice, Title: "office",
		Status: shared.RoomOpen, CreatedAt: now}
	if err := store.CreateRoom(ctx, room, []shared.RoomMember{
		{ID: "m-leader", RoomID: room.ID, AgentID: "leader-1", Role: shared.RoleLeader, DisplayName: "leader", JoinedAt: now},
		{ID: "m-created", RoomID: room.ID, AgentID: "niuma-created", Role: shared.RoleNiuma, DisplayName: "created", JoinedAt: now},
		{ID: "m-idle", RoomID: room.ID, AgentID: "niuma-idle", Role: shared.RoleNiuma, DisplayName: "idle", JoinedAt: now},
	}); err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	for _, id := range []string{"niuma-created", "niuma-idle"} {
		if err := store.ReplaceAgentToken(ctx, id, "hash-"+id, now); err != nil {
			t.Fatalf("ReplaceAgentToken %s: %v", id, err)
		}
		if err := store.SetSite(ctx, id, room.ID, now); err != nil {
			t.Fatalf("SetSite %s: %v", id, err)
		}
	}

	// A non-created niuma is never deleted (nor are its owned rows).
	removed, err := deleteInTx(store, ctx, "niuma-idle", room.ID, false)
	if err != nil || removed {
		t.Fatalf("DeleteUnstartedNiuma(idle) = %v, %v; want false, nil", removed, err)
	}
	if _, found, _ := store.GetAgent(ctx, "niuma-idle"); !found {
		t.Fatalf("idle niuma was deleted")
	}
	if _, _, found, _ := store.LookupTokenAny(ctx, "hash-niuma-idle"); !found {
		t.Fatalf("idle niuma token was deleted")
	}
	if _, found, _ := store.GetSite(ctx, "niuma-idle"); !found {
		t.Fatalf("idle niuma site was deleted")
	}

	// A created niuma is hard-deleted with its config, token, site and room
	// membership; an existing office room is kept for the remaining members.
	removed, err = deleteInTx(store, ctx, "niuma-created", room.ID, false)
	if err != nil || !removed {
		t.Fatalf("DeleteUnstartedNiuma(created) = %v, %v; want true, nil", removed, err)
	}
	if _, found, _ := store.GetAgent(ctx, "niuma-created"); found {
		t.Fatalf("created niuma row still exists")
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM agent_configs WHERE agent_id = ?`, "niuma-created").Scan(&n); err != nil || n != 0 {
		t.Fatalf("agent_configs rows after delete = %d err=%v", n, err)
	}
	if _, _, found, _ := store.LookupTokenAny(ctx, "hash-niuma-created"); found {
		t.Fatalf("created niuma token still exists")
	}
	if _, found, _ := store.GetSite(ctx, "niuma-created"); found {
		t.Fatalf("created niuma site still exists")
	}
	if _, found, _ := store.GetRoomMemberByAgent(ctx, room.ID, "niuma-created"); found {
		t.Fatalf("created niuma membership still exists")
	}
	if _, found, _ := store.GetRoom(ctx, room.ID); !found {
		t.Fatalf("existing office room was deleted")
	}

	// When this spawn created the office room, its removal deletes the room
	// and all its members too.
	mk("leader-2", shared.RoleLeader, shared.AgentIdle)
	mk("niuma-new-office", shared.RoleNiuma, shared.AgentCreated)
	newRoom := shared.Room{ID: "room-new-office", Kind: shared.RoomOffice, Title: "new office",
		Status: shared.RoomOpen, CreatedAt: now}
	if err := store.CreateRoom(ctx, newRoom, []shared.RoomMember{
		{ID: "m2-leader", RoomID: newRoom.ID, AgentID: "leader-2", Role: shared.RoleLeader, DisplayName: "leader", JoinedAt: now},
		{ID: "m2-niuma", RoomID: newRoom.ID, AgentID: "niuma-new-office", Role: shared.RoleNiuma, DisplayName: "n", JoinedAt: now},
	}); err != nil {
		t.Fatalf("CreateRoom new: %v", err)
	}
	if err := store.SetSite(ctx, "niuma-new-office", newRoom.ID, now); err != nil {
		t.Fatalf("SetSite new: %v", err)
	}
	removed, err = deleteInTx(store, ctx, "niuma-new-office", newRoom.ID, true)
	if err != nil || !removed {
		t.Fatalf("DeleteUnstartedNiuma(new office) = %v, %v; want true, nil", removed, err)
	}
	if _, found, _ := store.GetRoom(ctx, newRoom.ID); found {
		t.Fatalf("newly created office room still exists")
	}
	members, err := store.RoomMembers(ctx, newRoom.ID)
	if err != nil || len(members) != 0 {
		t.Fatalf("new office members = %+v err=%v, want none", members, err)
	}

	// Missing agents are a no-op.
	removed, err = deleteInTx(store, ctx, "missing", "", false)
	if err != nil || removed {
		t.Fatalf("DeleteUnstartedNiuma(missing) = %v, %v; want false, nil", removed, err)
	}
}

func deleteInTx(store ports.Store, ctx context.Context, agentID, officeRoomID string, deleteOffice bool) (bool, error) {
	removed := false
	err := store.WithTx(ctx, func(q ports.Queries) error {
		var derr error
		removed, derr = q.DeleteUnstartedNiuma(ctx, agentID, officeRoomID, deleteOffice)
		return derr
	})
	return removed, err
}

// TestWithTxSerializesNiumaSlotClaim guards the atomic admission primitive the
// app relies on: the slot count and the created->starting transition share one
// immediate transaction, so concurrent starters for one leader admit at most max.
func TestWithTxSerializesNiumaSlotClaim(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	store := db.NewStore()
	now := "2026-12-28T00:00:00Z"

	leader := shared.Agent{ID: "leader", Role: shared.RoleLeader, Name: "leader",
		Status: shared.AgentIdle, Runtime: shared.RuntimeFake, CreatedAt: now, UpdatedAt: now}
	if err := store.CreateAgent(ctx, leader, `{"runtime":"fake"}`); err != nil {
		t.Fatalf("CreateAgent leader: %v", err)
	}
	const niumaCount = 6
	ids := make([]string, niumaCount)
	for i := range ids {
		ids[i] = fmt.Sprintf("niuma-%d", i)
		n := shared.Agent{ID: ids[i], Role: shared.RoleNiuma, Name: ids[i], LeaderID: "leader",
			Status: shared.AgentCreated, Runtime: shared.RuntimeFake, CreatedAt: now, UpdatedAt: now}
		if err := store.CreateAgent(ctx, n, `{"runtime":"fake"}`); err != nil {
			t.Fatalf("CreateAgent niuma: %v", err)
		}
	}

	const max = 2
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, niumaCount)
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			<-start
			errs[i] = store.WithTx(ctx, func(q ports.Queries) error {
				children, err := q.AgentsByLeader(ctx, "leader")
				if err != nil {
					return err
				}
				active := 0
				for _, ch := range children {
					if ch.Role != shared.RoleNiuma || ch.ID == id {
						continue
					}
					switch ch.Status {
					case shared.AgentStarting, shared.AgentIdle, shared.AgentRunning, shared.AgentStalled:
						active++
					}
				}
				if active >= max {
					return errors.New("quota")
				}
				moved, err := q.UpdateAgentStatusFrom(ctx, id, shared.AgentStarting, "", now, []string{shared.AgentCreated})
				if err != nil || !moved {
					return errors.New("not moved")
				}
				return nil
			})
		}(i, id)
	}
	close(start)
	wg.Wait()

	claimed := 0
	for i, err := range errs {
		if err == nil {
			claimed++
			if got, _, _ := store.GetAgent(ctx, ids[i]); got.Status != shared.AgentStarting {
				t.Fatalf("winner %s status = %q, want starting", ids[i], got.Status)
			}
		}
	}
	if claimed != max {
		t.Fatalf("concurrent slot claims = %d, want %d", claimed, max)
	}
}
