package work

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestProjectActorCanEdit pins D3 §13.5: leaders and the cos are
// project-class actors (they may edit work objects regardless of owner), while
// niuma only edits what it owns and other roles are not project actors.
func TestProjectActorCanEdit(t *testing.T) {
	for _, role := range []string{shared.RoleLeader, shared.RoleCoS} {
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

// TestStarterPlaybookPRDV10 pins the PRD 8.7 six-section starter draft plus the
// trailing `## 文档` Hub/repo boundary section: no Track placeholder item (Track
// parses as empty), exact Track/Frame/Brief/Handback/Rollup/Proposal guidance,
// the doc-boundary rules after Proposal, and the empty-content fallback paths.
func TestStarterPlaybookPRDV10(t *testing.T) {
	starter := StarterPlaybook()
	// Byte-identical pin for the embedded starter template output (pre- and
	// post-template extraction).
	const wantStarterSHA256 = "5d280bf91e32fadf38aebfb5264091a348bcb94ba4ff188a921d751e23fbc43d"
	const wantStarterLen = 1244
	sum := sha256.Sum256([]byte(starter))
	if got := hex.EncodeToString(sum[:]); got != wantStarterSHA256 {
		t.Fatalf("StarterPlaybook sha256 = %s, want %s\n%s", got, wantStarterSHA256, starter)
	}
	if len(starter) != wantStarterLen {
		t.Fatalf("StarterPlaybook length = %d bytes, want %d", len(starter), wantStarterLen)
	}
	if starter != strings.TrimSpace(starter) {
		t.Fatalf("StarterPlaybook must not have leading/trailing whitespace")
	}
	wantSections := []struct {
		heading string
		wants   []string
	}{
		{"## Track", []string{"还没有分。做过两三个 issue、看得出分几条线之后再分。"}},
		{"## Frame", []string{"怎样算完成：每条能答「是」或「否」，写明用什么证明", "动哪里，不动哪里", "拆成哪些 task，谁先谁后"}},
		{"## Brief", []string{"要什么结果，只改哪里，不能动什么", "要过哪些检查，交回什么", "先问再做：发布、删除、花钱、对外发消息"}},
		{"## Handback", []string{"没做到和没验证的写在最前", "对着 Brief 逐条写结果，附上打得开的链接"}},
		{"## Rollup", []string{"有变化就说：做完了什么、卡在哪、接下来做什么", "请验收时，对着 Frame 逐条写结果和证据"}},
		{"## Proposal", []string{"背景、几个方案和代价、推荐哪个"}},
		{"## 文档", []string{
			"外部开发者单独 clone 仓库",
			"他应该看到的放仓库，他不需要看到的放 Hub",
			"放仓库：产品、架构、代码、运行、测试、发布等外部开发者需要的文档",
			"不写团队成员/Leader/分工、工作日志、Hub 使用情况、内部 issue/房间/巡检过程",
			"放 Hub：团队内部分工与协调、工作日志、当前开发重心、Playbook、白板、issue 与验收过程",
			"写或改仓库文档前，先按这条判准自查",
		}},
	}
	last := -1
	for _, sec := range wantSections {
		idx := strings.Index(starter, sec.heading+"\n")
		if idx < 0 || idx <= last {
			t.Fatalf("StarterPlaybook missing/out-of-order heading %q:\n%s", sec.heading, starter)
		}
		last = idx
		for _, want := range sec.wants {
			if !strings.Contains(starter, want) {
				t.Fatalf("StarterPlaybook missing %q in %s", want, sec.heading)
			}
		}
	}
	if strings.Contains(starter, "- 名称：") || strings.Contains(starter, "# Playbook") {
		t.Fatalf("StarterPlaybook must not contain a Track placeholder or extra heading:\n%s", starter)
	}
	if tracks := PlaybookTracks(starter); len(tracks) != 0 {
		t.Fatalf("StarterPlaybook Track parsed to %v, want empty", tracks)
	}
	if got := ApplyStarterPlaybookContent(""); got != starter {
		t.Fatalf("ApplyStarterPlaybookContent(\"\") = %q, want starter", got)
	}
	if got := ApplyStarterPlaybookContent("custom"); got != "custom" {
		t.Fatalf("ApplyStarterPlaybookContent(custom) = %q", got)
	}
	proj := ApplyStarterPlaybook(shared.Project{ID: "p1"})
	if proj.Playbook != starter {
		t.Fatalf("ApplyStarterPlaybook empty = %q, want starter", proj.Playbook)
	}
	if proj2 := ApplyStarterPlaybook(shared.Project{ID: "p1", Playbook: "kept"}); proj2.Playbook != "kept" {
		t.Fatalf("ApplyStarterPlaybook overwrote existing playbook")
	}
}
