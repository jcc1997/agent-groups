package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// testProjection builds a ViewerProjection with pure in-memory CoS and agent
// lookups so the projection matrix can be tested without storage.
func testProjection(audience Audience) ViewerProjection {
	cos := shared.RequestActor{ID: "cos_1", Name: "Old Humpy", Role: shared.RoleCoS}
	agents := map[string]shared.Agent{
		"cos_1":    {ID: "cos_1", Name: "Old Humpy", Role: shared.RoleCoS},
		"leader_1": {ID: "leader_1", Name: "Leader", Role: shared.RoleLeader},
		"niuma_1":  {ID: "niuma_1", Name: "阿牛", Role: shared.RoleNiuma},
	}
	return ViewerProjection{
		audience: audience,
		cosActor: func(context.Context) shared.RequestActor {
			return cos
		},
		lookupAgent: func(_ context.Context, id string) (shared.Agent, bool) {
			ag, ok := agents[id]
			return ag, ok
		},
	}
}

func projectionBossActor() shared.RequestActor {
	return shared.RequestActor{ID: shared.BossMemberID, Name: "Boss", Role: shared.RoleBoss, IsBoss: true}
}

func actorCopy(actor shared.RequestActor) *shared.RequestActor {
	c := actor
	return &c
}

type projectionFixture struct {
	name string
	msg  shared.Message
}

func projectionFixtures() []projectionFixture {
	boss := projectionBossActor()
	makeDecided := func(authorID, authorKind string, bossAuthored bool, viewID, viewURL string) shared.Message {
		return shared.Message{
			ID: "msg_decided", RoomID: "room_1", Seq: 2,
			AuthorID: authorID, AuthorKind: authorKind,
			BossAuthored: bossAuthored,
			ViewID:       viewID, ViewURL: viewURL,
			Content: shared.Content{shared.TextPart("请审批")},
			Requests: []shared.MessageRequestState{{
				Status:    shared.RequestStatusApproved,
				DecidedBy: actorCopy(boss),
			}},
			Decisions: []shared.MessageDecisionSummary{{
				Request:   "msg_req",
				Kind:      shared.RequestKindFinalRollup,
				Title:     "请验收",
				Approve:   true,
				DecidedBy: actorCopy(boss),
			}},
			CreatedAt: "2026-12-28T00:00:00Z",
		}
	}
	return []projectionFixture{
		{
			name: "BossAuthored CoS message with page context",
			msg: shared.Message{
				ID: "msg_1", RoomID: "room_1", Seq: 1,
				AuthorID: "cos_1", AuthorKind: shared.AuthorCoS,
				BossAuthored: true,
				ViewID:       "view-secret", ViewURL: "/projects/p1#boss",
				Content:   shared.Content{shared.TextPart("按钮放底部")},
				Data:      json.RawMessage(`{"note":"ok"}`),
				CreatedAt: "2026-12-28T00:00:00Z",
			},
		},
		{
			name: "ordinary CoS message",
			msg: shared.Message{
				ID: "msg_2", RoomID: "room_1", Seq: 2,
				AuthorID: "cos_1", AuthorKind: shared.AuthorCoS,
				Content:   shared.Content{shared.TextPart("CoS 普通消息")},
				CreatedAt: "2026-12-28T00:00:00Z",
			},
		},
		{
			name: "legacy raw Boss message",
			msg: shared.Message{
				ID: "msg_legacy", RoomID: "room_1", Seq: 3,
				AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss,
				ViewID: "view-secret", ViewURL: "/projects/p1#boss",
				Content:   shared.Content{shared.TextPart("旧版消息")},
				CreatedAt: "2026-12-28T00:00:00Z",
			},
		},
		{
			name: "Leader message with Boss-decided request and decision",
			msg:  makeDecided("leader_1", shared.AuthorLeader, false, "view-secret", "/projects/p1#boss"),
		},
		{
			name: "Niuma message with Boss-decided request and decision",
			msg:  makeDecided("niuma_1", shared.AuthorNiuma, false, "view-secret", "/projects/p1#boss"),
		},
		{
			name: "BossAuthored CoS decision with Boss decidedBy and page context",
			msg:  makeDecided("cos_1", shared.AuthorCoS, true, "view-secret", "/projects/p1#boss"),
		},
	}
}

func TestViewerProjectionMessageMatrix(t *testing.T) {
	ctx := context.Background()
	cosActor := shared.RequestActor{ID: "cos_1", Name: "Old Humpy", Role: shared.RoleCoS}
	audiences := []Audience{AudienceBoss, AudienceCoS, AudienceTeam}

	for _, fixture := range projectionFixtures() {
		for _, audience := range audiences {
			label := fixture.name + "/" + audienceName(audience)
			t.Run(label, func(t *testing.T) {
				original := fixture.msg
				// Keep independent copies of original decidedBy actors to prove
				// projection never mutates the caller's message.
				originalRequestActor := shared.RequestActor{}
				if len(original.Requests) > 0 && original.Requests[0].DecidedBy != nil {
					originalRequestActor = *original.Requests[0].DecidedBy
				}
				projected := testProjection(audience).ProjectMessage(ctx, fixture.msg)
				rawBytes, err := json.Marshal(projected)
				if err != nil {
					t.Fatalf("marshal projected message: %v", err)
				}
				raw := string(rawBytes)

				switch audience {
				case AudienceBoss:
					if projected.ViewID != original.ViewID || projected.ViewURL != original.ViewURL {
						t.Fatalf("Boss view context = id:%q url:%q, want id:%q url:%q",
							projected.ViewID, projected.ViewURL, original.ViewID, original.ViewURL)
					}
					if projected.BossAuthored != original.BossAuthored {
						t.Fatalf("Boss bossAuthored = %v, want %v", projected.BossAuthored, original.BossAuthored)
					}
					if original.BossAuthored && !strings.Contains(raw, `"bossAuthored":true`) {
						t.Fatalf("Boss JSON missing bossAuthored: %s", raw)
					}
					if original.ViewURL != "" && !strings.Contains(raw, `"viewUrl":"`+original.ViewURL+`"`) {
						t.Fatalf("Boss JSON missing viewUrl: %s", raw)
					}
					if original.ViewID != "" && strings.Contains(raw, `"viewId"`) {
						t.Fatalf("Boss JSON serialized internal viewId: %s", raw)
					}
					if hasBossDecision(original) && !strings.Contains(raw, `"isBoss":true`) {
						t.Fatalf("Boss JSON missing Boss decidedBy isBoss: %s", raw)
					}
					if isLegacyBossAuthor(original) && (projected.AuthorID != original.AuthorID || projected.AuthorKind != original.AuthorKind) {
						t.Fatalf("Boss legacy author = %s/%s, want stored %s/%s", projected.AuthorID, projected.AuthorKind, original.AuthorID, original.AuthorKind)
					}
				case AudienceCoS:
					if projected.ViewID != "" || projected.ViewURL != "" {
						t.Fatalf("CoS view context = id:%q url:%q, want stripped", projected.ViewID, projected.ViewURL)
					}
					if projected.BossAuthored != original.BossAuthored {
						t.Fatalf("CoS bossAuthored = %v, want %v", projected.BossAuthored, original.BossAuthored)
					}
					for _, forbidden := range []string{"viewUrl", "viewId", "view-secret", "/projects/p1#boss"} {
						if strings.Contains(raw, forbidden) {
							t.Fatalf("CoS JSON leaked %q: %s", forbidden, raw)
						}
					}
					if original.BossAuthored && !strings.Contains(raw, `"bossAuthored":true`) {
						t.Fatalf("CoS JSON lost bossAuthored: %s", raw)
					}
					if hasBossDecision(original) && !strings.Contains(raw, `"isBoss":true`) {
						t.Fatalf("CoS JSON lost Boss decidedBy identity: %s", raw)
					}
					if isLegacyBossAuthor(original) && (projected.AuthorID != original.AuthorID || projected.AuthorKind != original.AuthorKind) {
						t.Fatalf("CoS legacy author = %s/%s, want stored %s/%s", projected.AuthorID, projected.AuthorKind, original.AuthorID, original.AuthorKind)
					}
				case AudienceTeam:
					if projected.ViewID != "" || projected.ViewURL != "" {
						t.Fatalf("Team view context = id:%q url:%q, want stripped", projected.ViewID, projected.ViewURL)
					}
					if projected.BossAuthored {
						t.Fatalf("Team bossAuthored = true, want stripped")
					}
					for _, forbidden := range []string{
						`"Boss"`, `"boss"`, "bossAuthored", "boss_authored", "isBoss", "delegatedByBoss",
						"viewUrl", "viewId", "view-secret", "/projects/p1#boss", "Boss 说的",
					} {
						if strings.Contains(raw, forbidden) {
							t.Fatalf("Team JSON leaked %q: %s", forbidden, raw)
						}
					}
					if isLegacyBossAuthor(original) {
						if projected.AuthorID != cosActor.ID || projected.AuthorKind != shared.AuthorCoS {
							t.Fatalf("Team legacy author = %s/%s, want CoS %s/%s", projected.AuthorID, projected.AuthorKind, cosActor.ID, shared.AuthorCoS)
						}
						author := testProjection(audience).AuthorIdentity(ctx, original)
						wantAuthor := ProjectedAuthor{ID: cosActor.ID, Name: cosActor.Name, Role: cosActor.Role, Kind: shared.AuthorCoS}
						if author != wantAuthor {
							t.Fatalf("Team legacy author identity = %+v, want %+v", author, wantAuthor)
						}
						authorRaw, merr := json.Marshal(author)
						if merr != nil {
							t.Fatalf("marshal author identity: %v", merr)
						}
						if strings.Contains(strings.ToLower(string(authorRaw)), "boss") {
							t.Fatalf("Team legacy author identity leaked Boss: %s", authorRaw)
						}
					}
					for _, req := range projected.Requests {
						if req.DecidedBy != nil && !sameActor(*req.DecidedBy, cosActor) {
							t.Fatalf("Team request decidedBy = %+v, want CoS %+v", *req.DecidedBy, cosActor)
						}
					}
					for _, dec := range projected.Decisions {
						if dec.DecidedBy != nil && !sameActor(*dec.DecidedBy, cosActor) {
							t.Fatalf("Team decision decidedBy = %+v, want CoS %+v", *dec.DecidedBy, cosActor)
						}
					}
				}
				// The caller's message (and its decidedBy actors) is never mutated.
				if len(original.Requests) > 0 && original.Requests[0].DecidedBy != nil {
					if !sameActor(*original.Requests[0].DecidedBy, originalRequestActor) {
						t.Fatalf("projection mutated input request actor: %+v", *original.Requests[0].DecidedBy)
					}
				}
				if len(fixture.msg.Requests) > 0 && !sameActor(*fixture.msg.Requests[0].DecidedBy, originalRequestActor) {
					t.Fatalf("projection mutated fixture actor: %+v", *fixture.msg.Requests[0].DecidedBy)
				}
			})
		}
	}
}

func audienceName(audience Audience) string {
	switch audience {
	case AudienceBoss:
		return "boss"
	case AudienceCoS:
		return "cos"
	default:
		return "team"
	}
}

func hasBossDecision(m shared.Message) bool {
	for _, r := range m.Requests {
		if isBossActor(r.DecidedBy) {
			return true
		}
	}
	for _, d := range m.Decisions {
		if isBossActor(d.DecidedBy) {
			return true
		}
	}
	return false
}

func sameActor(a, b shared.RequestActor) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Role == b.Role && a.IsBoss == b.IsBoss
}

func TestViewerProjectionRequestActorMasking(t *testing.T) {
	ctx := context.Background()
	boss := projectionBossActor()
	leader := shared.RequestActor{ID: "leader_1", Name: "Leader", Role: shared.RoleLeader}
	cos := shared.RequestActor{ID: "cos_1", Name: "Old Humpy", Role: shared.RoleCoS}

	for _, audience := range []Audience{AudienceBoss, AudienceCoS} {
		p := testProjection(audience)
		for _, actor := range []*shared.RequestActor{nil, &boss, &leader} {
			got := p.ProjectRequestActor(ctx, actor)
			if actor == nil {
				if got != nil {
					t.Fatalf("%s nil actor = %+v, want nil", audienceName(audience), got)
				}
				continue
			}
			if !sameActor(*got, *actor) {
				t.Fatalf("%s actor %+v = %+v, want unchanged", audienceName(audience), *actor, *got)
			}
		}
	}

	team := testProjection(AudienceTeam)
	if got := team.ProjectRequestActor(ctx, nil); got != nil {
		t.Fatalf("team nil actor = %+v, want nil", got)
	}
	if got := team.ProjectRequestActor(ctx, &leader); !sameActor(*got, leader) {
		t.Fatalf("team non-Boss actor = %+v, want unchanged", *got)
	}
	for _, bossActor := range []*shared.RequestActor{
		&boss,
		{ID: shared.BossMemberID, Name: "someone", Role: shared.RoleLeader},
		{ID: "someone", Name: "someone", Role: shared.RoleBoss},
	} {
		got := team.ProjectRequestActor(ctx, bossActor)
		if got == nil || !sameActor(*got, cos) {
			t.Fatalf("team Boss actor = %+v, want CoS %+v", got, cos)
		}
	}
}

func TestViewerProjectionNoticeAuthorMatrix(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		msg  shared.Message
		want map[Audience]string
	}{
		{
			name: "BossAuthored CoS message",
			msg:  shared.Message{AuthorID: "cos_1", AuthorKind: shared.AuthorCoS, BossAuthored: true},
			want: map[Audience]string{
				AudienceBoss: "Old Humpy",
				AudienceCoS:  "Old Humpy（Boss 说的）",
				AudienceTeam: "Old Humpy",
			},
		},
		{
			name: "ordinary CoS message",
			msg:  shared.Message{AuthorID: "cos_1", AuthorKind: shared.AuthorCoS},
			want: map[Audience]string{
				AudienceBoss: "Old Humpy",
				AudienceCoS:  "Old Humpy",
				AudienceTeam: "Old Humpy",
			},
		},
		{
			name: "Leader message",
			msg:  shared.Message{AuthorID: "leader_1", AuthorKind: shared.AuthorLeader},
			want: map[Audience]string{
				AudienceBoss: "Leader",
				AudienceCoS:  "Leader",
				AudienceTeam: "Leader",
			},
		},
		{
			name: "Niuma message",
			msg:  shared.Message{AuthorID: "niuma_1", AuthorKind: shared.AuthorNiuma},
			want: map[Audience]string{
				AudienceBoss: "阿牛",
				AudienceCoS:  "阿牛",
				AudienceTeam: "阿牛",
			},
		},
		{
			name: "legacy raw Boss message",
			msg:  shared.Message{AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss},
			want: map[Audience]string{
				AudienceBoss: "Boss",
				AudienceCoS:  "Boss",
				AudienceTeam: "Old Humpy",
			},
		},
		{
			name: "unknown author falls back to id",
			msg:  shared.Message{AuthorID: "ghost", AuthorKind: shared.AuthorLeader},
			want: map[Audience]string{
				AudienceBoss: "ghost",
				AudienceCoS:  "ghost",
				AudienceTeam: "ghost",
			},
		},
	}
	for _, tc := range cases {
		for _, audience := range []Audience{AudienceBoss, AudienceCoS, AudienceTeam} {
			t.Run(tc.name+"/"+audienceName(audience), func(t *testing.T) {
				got := testProjection(audience).ProjectNoticeAuthor(ctx, tc.msg)
				if got != tc.want[audience] {
					t.Fatalf("notice author = %q, want %q", got, tc.want[audience])
				}
				if audience == AudienceTeam && strings.Contains(got, "Boss") {
					t.Fatalf("Team notice author leaked Boss: %q", got)
				}
			})
		}
	}
}

func TestViewerProjectionAuthorIdentity(t *testing.T) {
	ctx := context.Background()
	cosAuthor := ProjectedAuthor{ID: "cos_1", Name: "Old Humpy", Role: shared.RoleCoS, Kind: shared.AuthorCoS}
	bossAuthor := ProjectedAuthor{ID: shared.BossMemberID, Name: "Boss", Role: shared.RoleBoss, Kind: shared.AuthorBoss}
	same := func(author ProjectedAuthor) map[Audience]ProjectedAuthor {
		return map[Audience]ProjectedAuthor{AudienceBoss: author, AudienceCoS: author, AudienceTeam: author}
	}
	cases := []struct {
		name string
		msg  shared.Message
		want map[Audience]ProjectedAuthor
	}{
		{"CoS", shared.Message{AuthorID: "cos_1", AuthorKind: shared.AuthorCoS}, same(cosAuthor)},
		{"Leader", shared.Message{AuthorID: "leader_1", AuthorKind: shared.AuthorLeader}, same(ProjectedAuthor{ID: "leader_1", Name: "Leader", Role: shared.RoleLeader, Kind: shared.AuthorLeader})},
		{"Niuma", shared.Message{AuthorID: "niuma_1", AuthorKind: shared.AuthorNiuma}, same(ProjectedAuthor{ID: "niuma_1", Name: "阿牛", Role: shared.RoleNiuma, Kind: shared.AuthorNiuma})},
		{"system", shared.Message{AuthorID: shared.AuthorSystem, AuthorKind: shared.AuthorSystem}, same(ProjectedAuthor{ID: shared.AuthorSystem, Name: "System", Role: shared.AuthorSystem, Kind: shared.AuthorSystem})},
		// Legacy raw Boss: Boss and CoS keep the Boss identity; Team sees the
		// CoS identity so no Boss id/name/role/kind leaks to Leader/Niuma.
		{"legacy raw Boss", shared.Message{AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss}, map[Audience]ProjectedAuthor{
			AudienceBoss: bossAuthor,
			AudienceCoS:  bossAuthor,
			AudienceTeam: cosAuthor,
		}},
		{"unknown", shared.Message{AuthorID: "ghost", AuthorKind: shared.AuthorLeader}, same(ProjectedAuthor{ID: "ghost", Name: "ghost", Role: shared.AuthorLeader, Kind: shared.AuthorLeader})},
	}
	for _, tc := range cases {
		for _, audience := range []Audience{AudienceBoss, AudienceCoS, AudienceTeam} {
			t.Run(tc.name+"/"+audienceName(audience), func(t *testing.T) {
				got := testProjection(audience).AuthorIdentity(ctx, tc.msg)
				if got != tc.want[audience] {
					t.Fatalf("author identity = %+v, want %+v", got, tc.want[audience])
				}
				if audience == AudienceTeam {
					raw, merr := json.Marshal(got)
					if merr != nil {
						t.Fatalf("marshal author identity: %v", merr)
					}
					if strings.Contains(strings.ToLower(string(raw)), "boss") {
						t.Fatalf("Team author identity leaked Boss: %s", raw)
					}
				}
			})
		}
	}
}

func TestViewerProjectionLegacyBossWithoutCoSFallback(t *testing.T) {
	ctx := context.Background()
	proj := ViewerProjection{
		audience: AudienceTeam,
		cosActor: func(context.Context) shared.RequestActor {
			return shared.RequestActor{ID: shared.RoleCoS, Name: "CoS", Role: shared.RoleCoS}
		},
	}
	msg := shared.Message{
		ID: "msg_legacy", RoomID: "room_1", Seq: 1,
		AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss,
		Content: shared.Content{shared.TextPart("旧版消息")},
	}
	want := ProjectedAuthor{ID: shared.RoleCoS, Name: "CoS", Role: shared.RoleCoS, Kind: shared.AuthorCoS}
	if got := proj.AuthorIdentity(ctx, msg); got != want {
		t.Fatalf("fallback author identity = %+v, want %+v", got, want)
	}
	projected := proj.ProjectMessage(ctx, msg)
	if projected.AuthorID != want.ID || projected.AuthorKind != want.Kind {
		t.Fatalf("fallback projected author = %s/%s, want %s/%s", projected.AuthorID, projected.AuthorKind, want.ID, want.Kind)
	}
	raw, err := json.Marshal(projected)
	if err != nil {
		t.Fatalf("marshal projected message: %v", err)
	}
	if strings.Contains(strings.ToLower(string(raw)), "boss") {
		t.Fatalf("fallback projected message leaked Boss: %s", raw)
	}
}

func TestViewerProjectionSearchableTextWhitelist(t *testing.T) {
	msg := shared.Message{
		AuthorID: "cos_1", AuthorKind: shared.AuthorCoS, BossAuthored: true,
		ViewID: "view-secret", ViewURL: "/projects/secret-view",
		Content: shared.Content{
			shared.TextPart("plain visible"),
			shared.LinkPart("https://example.com/secret-link"),
			shared.ImagePart(shared.ImageContent{ID: "img_1", URL: "https://example.com/secret-image"}),
			shared.RequestPart(shared.RequestContent{
				Kind: shared.RequestKindProposal, URL: "https://example.com/secret-request-url",
				Body: "BODY", Title: "TITLE", Background: "BG", DesiredResult: "DESIRED",
			}),
		},
		Data: json.RawMessage(`{"note":"secret-data"}`),
	}
	for _, audience := range []Audience{AudienceBoss, AudienceCoS, AudienceTeam} {
		t.Run(audienceName(audience), func(t *testing.T) {
			text := testProjection(audience).SearchableText(msg)
			for _, want := range []string{"plain visible", "BODY", "TITLE", "BG", "DESIRED"} {
				if !strings.Contains(text, want) {
					t.Fatalf("searchable text missing %q: %q", want, text)
				}
			}
			for _, forbidden := range []string{
				"secret-link", "secret-image", "secret-request-url", "view-secret",
				"secret-view", "secret-data", "bossAuthored",
			} {
				if strings.Contains(text, forbidden) {
					t.Fatalf("searchable text leaked %q: %q", forbidden, text)
				}
			}
		})
	}
}

func TestStripReservedBossMarkerData(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"invalid unchanged", `not-json`, `not-json`},
		{"no marker unchanged", `{"note":"ok"}`, `{"note":"ok"}`},
		{"markers only becomes empty object", `{"bossAuthored":true,"boss_authored":true}`, `{}`},
		{"markers stripped, other keys kept", `{"bossAuthored":true,"boss_authored":true,"delegatedByBoss":"x","spokenByBoss":true,"note":"ok"}`, `{"note":"ok"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(stripReservedBossMarkerData(json.RawMessage(tc.in)))
			if got != tc.want {
				t.Fatalf("stripped data = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDecisionAuditActor(t *testing.T) {
	cases := []struct {
		name string
		msg  shared.Message
		want string
	}{
		{"BossAuthored decision records Boss", shared.Message{AuthorID: "cos_1", BossAuthored: true}, shared.BossMemberID},
		{"agent decision records author", shared.Message{AuthorID: " leader_1 "}, "leader_1"},
		{"legacy raw Boss decision records author", shared.Message{AuthorID: shared.BossMemberID}, shared.BossMemberID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := decisionAuditActor(tc.msg); got != tc.want {
				t.Fatalf("audit actor = %q, want %q", got, tc.want)
			}
		})
	}
}
