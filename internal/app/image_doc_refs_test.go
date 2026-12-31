package app

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/platform/token"
)

// imageReadErr runs ImageForRead as an agent and returns the domain error
// (nil when the read is allowed).
func imageReadErr(env *appEnv, imageID, agentID string) *shared.Error {
	env.t.Helper()
	_, _, err := env.app.ImageForRead(context.Background(), imageID, token.KindAgent, agentID)
	if err == nil {
		return nil
	}
	se, ok := shared.AsError(err)
	if !ok {
		env.t.Fatalf("ImageForRead returned non-domain error: %v", err)
	}
	return se
}

func mustUploadImage(t *testing.T, env *appEnv, uploaderID string, tag byte) shared.ImageUploadResult {
	t.Helper()
	res, err := env.app.UploadImage(context.Background(), uploaderID, pngBytes(40, tag))
	if err != nil {
		t.Fatalf("UploadImage: %v", err)
	}
	return res
}

// TestImageUploadTool covers the image_upload MCP tool: CoS/Leader only,
// base64 with an optional data URL prefix, reuse of the pool limits/dedupe, and
// the image.upload audit row.
func TestImageUploadTool(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.ImageMaxBytes = 64
		d.ImagePoolMaxBytes = 100
		d.PublicURL = "https://hub.example.com"
	})
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("图片上传 leader")
	niuma, err := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{
		Name: "图片上传 Niuma", Runtime: shared.RuntimeDSH, Prompt: "do",
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("CreateNiuma: %v", err)
	}
	cos, cerr := env.app.CreateCoS(ctx, CreateCoSInput{Runtime: shared.RuntimeDSH})
	if cerr != nil {
		t.Fatalf("CreateCoS: %v", cerr)
	}

	encode := func(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
	raw := pngBytes(40, 'a')
	out, serr := env.callTool(leaderID, "image_upload", map[string]any{
		"data":     "data:image/png;base64," + encode(raw),
		"filename": "shot.png",
	})
	if serr != nil {
		t.Fatalf("leader image_upload: %v", serr)
	}
	res, _ := out.(map[string]any)
	imageID, _ := res["id"].(string)
	if imageID == "" || res["url"] != "https://hub.example.com/api/v1/images/"+imageID ||
		res["size"] != float64(40) || res["contentType"] != "image/png" || res["sha256"] == "" {
		t.Fatalf("image_upload result = %v", res)
	}

	// Audit row records who uploaded which image.
	row := env.db.QueryRow(`SELECT actor_id, target, detail FROM audit_log WHERE action = 'image.upload' ORDER BY id DESC LIMIT 1`)
	var actorID, target, detail string
	if err := row.Scan(&actorID, &target, &detail); err != nil {
		t.Fatalf("read image.upload audit: %v", err)
	}
	if actorID != leaderID || target != imageID {
		t.Fatalf("audit actor/target = %q/%q, want %q/%q", actorID, target, leaderID, imageID)
	}
	for _, want := range []string{leaderID, imageID, `"size":40`, "image/png", "shot.png"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("audit detail %q missing %q", detail, want)
		}
	}

	// Same bytes dedupe to the same pool row; whitespace-wrapped raw base64
	// (no data URL prefix) is accepted too.
	wrapped := encode(raw)
	wrapped = wrapped[:20] + "\n" + wrapped[20:]
	dup, serr := env.callTool(leaderID, "image_upload", map[string]any{"data": wrapped})
	if serr != nil {
		t.Fatalf("dedupe upload: %v", serr)
	}
	if got := dup.(map[string]any)["id"]; got != imageID {
		t.Fatalf("dedupe id = %v, want %s", got, imageID)
	}

	// CoS can upload too.
	if _, serr := env.callTool(cos.Agent.ID, "image_upload", map[string]any{"data": encode(pngBytes(30, 'c'))}); serr != nil {
		t.Fatalf("cos image_upload: %v", serr)
	}
	// Niuma is not allowed.
	if _, serr := env.callTool(niuma.Agent.ID, "image_upload", map[string]any{"data": encode(pngBytes(30, 'd'))}); serr == nil || serr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma image_upload error = %v, want TOOL_FORBIDDEN", serr)
	}

	// Non-image, invalid base64, oversized, and over-quota uploads all fail
	// with the existing pool error codes.
	if _, serr := env.callTool(leaderID, "image_upload", map[string]any{"data": encode([]byte("plain text"))}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("non-image error = %v, want BAD_ARG", serr)
	}
	if _, serr := env.callTool(leaderID, "image_upload", map[string]any{"data": "not base64!"}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("invalid base64 error = %v, want BAD_ARG", serr)
	}
	if _, serr := env.callTool(leaderID, "image_upload", map[string]any{"data": encode(pngBytes(65, 'b'))}); serr == nil || serr.Code != shared.CodePayloadTooLarge {
		t.Fatalf("oversized error = %v, want PAYLOAD_TOO_LARGE", serr)
	}
	// 40 + 30 = 70 used of 100; a distinct 40-byte image exceeds the quota.
	if _, serr := env.callTool(leaderID, "image_upload", map[string]any{"data": encode(pngBytes(40, 'e'))}); serr == nil || serr.Code != shared.CodeConflict {
		t.Fatalf("over-quota error = %v, want CONFLICT", serr)
	}
}

func TestExtractKnowledgeImageIDs(t *testing.T) {
	cases := []struct {
		name      string
		content   string
		publicURL string
		want      []string
	}{
		{"relative image", "![a](/api/v1/images/img_1)", "", []string{"img_1"}},
		{"link with title", `[b](/api/v1/images/img_2 "title")`, "", []string{"img_2"}},
		{"angle destination", "![c](</api/v1/images/img_3>)", "", []string{"img_3"}},
		{"bare relative", "![d](api/v1/images/img_4)", "", []string{"img_4"}},
		{"query string", "![e](/api/v1/images/img_5?w=100)", "", []string{"img_5"}},
		{"same-origin absolute", "![f](https://hub.example.com/api/v1/images/img_6)", "https://hub.example.com", []string{"img_6"}},
		{"same-origin base path", "![g](https://hub.example.com/base/api/v1/images/img_7)", "https://hub.example.com/base", []string{"img_7"}},
		{"foreign absolute", "![h](https://evil.example.com/api/v1/images/img_8)", "https://hub.example.com", nil},
		{"absolute without publicURL", "![i](https://hub.example.com/api/v1/images/img_9)", "", nil},
		{"bare url outside link", "see /api/v1/images/img_10", "", nil},
		{"dedupe", "![a](/api/v1/images/img_11) ![](/api/v1/images/img_11)", "", []string{"img_11"}},
		{"two images", "![a](/api/v1/images/img_12)\n![b](/api/v1/images/img_13)", "", []string{"img_12", "img_13"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractKnowledgeImageIDs(tc.content, tc.publicURL)
			if len(got) != len(tc.want) {
				t.Fatalf("ids = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("ids = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

// TestImageDocReferencePermission covers standard 3: an agent may read an
// image embedded in a knowledge document it can read, and loses access once
// the reference is removed or the document is deleted. Project knowledge is
// readable by any agent, agent-root docs only by their owner, and shared (boss)
// docs only by leaders/cos.
func TestImageDocReferencePermission(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("图片文档 leader")
	otherLeaderID, _, _ := env.createLeader("图片文档 other leader")
	niuma, nerr := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{
		Name: "图片文档 Niuma", Runtime: shared.RuntimeDSH, Prompt: "do",
	}, shared.BossMemberID)
	if nerr != nil {
		t.Fatalf("CreateNiuma: %v", nerr)
	}
	projOut, perr := env.createProjectAsBoss(t, map[string]any{"name": "图片文档项目"})
	if perr != nil {
		t.Fatalf("createProjectAsBoss: %v", perr)
	}
	projectID := projOut.(map[string]any)["id"].(string)

	// Uploaded by Boss so no agent can read it via uploader identity.
	img := mustUploadImage(t, env, shared.BossMemberID, 'p')
	if e := imageReadErr(env, img.ID, niuma.Agent.ID); e == nil || e.Code != shared.CodeForbidden {
		t.Fatalf("before doc binding: read = %v, want FORBIDDEN", e)
	}

	doc := "![evidence](/api/v1/images/" + img.ID + ")"
	if _, serr := env.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "acceptance/shot.md", "content": doc,
	}); serr != nil {
		t.Fatalf("kb_write: %v", serr)
	}
	// Project knowledge is readable by any agent: both agents can read the image.
	for _, aid := range []string{leaderID, otherLeaderID, niuma.Agent.ID} {
		if e := imageReadErr(env, img.ID, aid); e != nil {
			t.Fatalf("project doc reader %s read = %v", aid, e)
		}
	}

	// Rewriting the doc without the reference revokes access.
	if _, serr := env.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "acceptance/shot.md", "content": "no image here",
	}); serr != nil {
		t.Fatalf("kb_write rewrite: %v", serr)
	}
	if e := imageReadErr(env, img.ID, niuma.Agent.ID); e == nil || e.Code != shared.CodeForbidden {
		t.Fatalf("after ref removal: read = %v, want FORBIDDEN", e)
	}

	// Re-add, then delete the doc: the binding is cleaned up.
	if _, serr := env.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "acceptance/shot.md", "content": doc,
	}); serr != nil {
		t.Fatalf("kb_write re-add: %v", serr)
	}
	if e := imageReadErr(env, img.ID, niuma.Agent.ID); e != nil {
		t.Fatalf("after re-add read = %v", e)
	}
	if _, serr := env.callTool(leaderID, "kb_delete", map[string]any{
		"projectId": projectID, "path": "acceptance/shot.md",
	}); serr != nil {
		t.Fatalf("kb_delete: %v", serr)
	}
	if e := imageReadErr(env, img.ID, niuma.Agent.ID); e == nil || e.Code != shared.CodeForbidden {
		t.Fatalf("after doc delete: read = %v, want FORBIDDEN", e)
	}

	// Agent root: only the owner may read the doc (and therefore the image).
	agentImg := mustUploadImage(t, env, shared.BossMemberID, 'q')
	if _, serr := env.callTool(niuma.Agent.ID, "knowledge_write", map[string]any{
		"root": "agent", "path": "evidence.md",
		"content": "![x](/api/v1/images/" + agentImg.ID + ")",
	}); serr != nil {
		t.Fatalf("niuma knowledge_write agent root: %v", serr)
	}
	if e := imageReadErr(env, agentImg.ID, niuma.Agent.ID); e != nil {
		t.Fatalf("agent-root owner read = %v", e)
	}
	if e := imageReadErr(env, agentImg.ID, leaderID); e == nil || e.Code != shared.CodeForbidden {
		t.Fatalf("other agent via agent-root doc read = %v, want FORBIDDEN", e)
	}
	// Deleting the agent-root doc clears its binding.
	if _, serr := env.callTool(niuma.Agent.ID, "knowledge_delete", map[string]any{
		"root": "agent", "path": "evidence.md",
	}); serr != nil {
		t.Fatalf("niuma knowledge_delete: %v", serr)
	}
	if e := imageReadErr(env, agentImg.ID, niuma.Agent.ID); e == nil || e.Code != shared.CodeForbidden {
		t.Fatalf("agent-root owner after delete read = %v, want FORBIDDEN", e)
	}

	// Shared (boss) root: leaders/cos may read, niuma may not.
	bossImg := mustUploadImage(t, env, shared.BossMemberID, 'r')
	if _, serr := env.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "boss", "path": "prefs/evidence.md",
		"content": "![x](/api/v1/images/" + bossImg.ID + ")",
	}); serr != nil {
		t.Fatalf("leader knowledge_write boss root: %v", serr)
	}
	if e := imageReadErr(env, bossImg.ID, otherLeaderID); e != nil {
		t.Fatalf("leader via boss-root doc read = %v", e)
	}
	if e := imageReadErr(env, bossImg.ID, niuma.Agent.ID); e == nil || e.Code != shared.CodeForbidden {
		t.Fatalf("niuma via boss-root doc read = %v, want FORBIDDEN", e)
	}
}

// TestImageDocReferenceBossWriteAndForeignHost checks that a document written
// through BossWriteKnowledgeFile binds refs, and that a foreign-host absolute
// URL never grants access to a pool image.
func TestImageDocReferenceBossWriteAndForeignHost(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) { d.PublicURL = "https://hub.example.com" })
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Boss 写文档 leader")
	projOut, perr := env.createProjectAsBoss(t, map[string]any{"name": "Boss 写文档项目"})
	if perr != nil {
		t.Fatalf("createProjectAsBoss: %v", perr)
	}
	projectID := projOut.(map[string]any)["id"].(string)

	img := mustUploadImage(t, env, shared.BossMemberID, 's')
	if _, err := env.app.BossWriteKnowledgeFile(ctx, projectID, "docs/boss.md",
		"![x](https://hub.example.com/api/v1/images/"+img.ID+")"); err != nil {
		t.Fatalf("BossWriteKnowledgeFile: %v", err)
	}
	if e := imageReadErr(env, img.ID, leaderID); e != nil {
		t.Fatalf("same-origin absolute ref read = %v", e)
	}

	// Foreign absolute host must NOT bind.
	foreign := mustUploadImage(t, env, shared.BossMemberID, 't')
	if _, err := env.app.BossWriteKnowledgeFile(ctx, projectID, "docs/foreign.md",
		"![x](https://evil.example.com/api/v1/images/"+foreign.ID+")"); err != nil {
		t.Fatalf("BossWriteKnowledgeFile foreign: %v", err)
	}
	if e := imageReadErr(env, foreign.ID, leaderID); e == nil || e.Code != shared.CodeForbidden {
		t.Fatalf("foreign-host ref read = %v, want FORBIDDEN", e)
	}
	// The stored doc content is untouched (foreign URL stays plain text).
	data, rerr := env.app.docsStore().Read(ctx, files.DocRoot{Kind: "project", ProjectID: projectID}, "docs/foreign.md")
	if rerr != nil || !strings.Contains(string(data), "evil.example.com") {
		t.Fatalf("foreign doc content = %q err=%v", data, rerr)
	}
}
