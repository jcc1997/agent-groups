package agents

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"agent-groups/internal/domain/shared"
)

func builtinSkillsMapFS(t *testing.T) fstest.MapFS {
	t.Helper()
	entries, err := fs.ReadDir(skillsFS, "skills")
	if err != nil {
		t.Fatalf("read embedded skills dir: %v", err)
	}
	out := fstest.MapFS{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		raw, rerr := fs.ReadFile(skillsFS, "skills/"+e.Name())
		if rerr != nil {
			t.Fatalf("read embedded skill %s: %v", e.Name(), rerr)
		}
		out["skills/"+e.Name()] = &fstest.MapFile{Data: raw}
	}
	return out
}

func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

// TestBuiltinSkillMetadataSingleSource pins the skills/*.md frontmatter as the
// single source for BuiltinSkills, role defaults, SkillContent and the manifest:
// the exported values are derived by parseBuiltinSkillsFS, and changing one
// frontmatter block changes ids/order/role defaults/titles accordingly.
func TestBuiltinSkillMetadataSingleSource(t *testing.T) {
	manifest := BuiltinSkillManifest()
	if len(manifest) != len(BuiltinSkills) || len(manifest) != 9 {
		t.Fatalf("manifest=%d BuiltinSkills=%d, want 9", len(manifest), len(BuiltinSkills))
	}
	for i, m := range manifest {
		if m.ID != BuiltinSkills[i] {
			t.Fatalf("manifest[%d].ID = %q, BuiltinSkills[%d] = %q", i, m.ID, i, BuiltinSkills[i])
		}
		if m.Order != i+1 {
			t.Fatalf("manifest[%d] (%s) order = %d, want %d", i, m.ID, m.Order, i+1)
		}
		if strings.TrimSpace(m.Title) == "" || strings.TrimSpace(m.Description) == "" || len(m.DefaultRoles) == 0 {
			t.Fatalf("manifest[%d] (%s) incomplete: %+v", i, m.ID, m)
		}
		for _, role := range m.DefaultRoles {
			switch role {
			case shared.RoleCoS, shared.RoleLeader, shared.RoleNiuma:
			default:
				t.Fatalf("manifest[%d] (%s) unknown defaultRole %q", i, m.ID, role)
			}
		}
		gotMeta, ok := BuiltinSkillMetaByID(m.ID)
		if !ok || gotMeta.ID != m.ID || gotMeta.Title != m.Title || gotMeta.Description != m.Description ||
			gotMeta.Order != m.Order || strings.Join(gotMeta.DefaultRoles, ",") != strings.Join(m.DefaultRoles, ",") {
			t.Fatalf("BuiltinSkillMetaByID(%s) = %+v ok=%v, want %+v", m.ID, gotMeta, ok, m)
		}
		title, body := SkillContent(m.ID)
		if title != m.Title {
			t.Fatalf("SkillContent(%s) title = %q, want frontmatter title %q", m.ID, title, m.Title)
		}
		if strings.TrimSpace(body) == "" || strings.HasPrefix(body, "---") || strings.HasPrefix(body, "# ") ||
			strings.Contains(body, "defaultRoles:") {
			t.Fatalf("SkillContent(%s) body leaked frontmatter or H1: %q", m.ID, body[:min(len(body), 60)])
		}
	}
	// Role default lists are derived from defaultRoles (same fixed values).
	if got := strings.Join(DefaultCoSSkillIDs, ","); got != "chat-requirements,kickoff-project,talk-to-leaders,review-frame,show-boss-page" {
		t.Fatalf("DefaultCoSSkillIDs = %v", DefaultCoSSkillIDs)
	}
	if got := strings.Join(DefaultLeaderSkillIDs, ","); got != "write-frame,advance-issue,lead-niuma" {
		t.Fatalf("DefaultLeaderSkillIDs = %v", DefaultLeaderSkillIDs)
	}
	if got := strings.Join(DefaultNiumaSkillIDs, ","); got != "do-task" {
		t.Fatalf("DefaultNiumaSkillIDs = %v", DefaultNiumaSkillIDs)
	}
	// Exports equal a fresh parse of the embedded FS (one code path).
	metas, bodies, err := parseBuiltinSkillsFS(skillsFS)
	if err != nil {
		t.Fatalf("parseBuiltinSkillsFS(embedded): %v", err)
	}
	if strings.Join(builtinSkillIDsFrom(metas), ",") != strings.Join(BuiltinSkills, ",") {
		t.Fatalf("fresh parse ids = %v, BuiltinSkills = %v", builtinSkillIDsFrom(metas), BuiltinSkills)
	}
	for _, m := range manifest {
		_, body := SkillContent(m.ID)
		if bodies[m.ID] != body {
			t.Fatalf("SkillContent(%s) differs from parsed body", m.ID)
		}
	}

	// Changing ONE frontmatter block changes order, title, description and
	// role defaults together (no parallel Go map to update).
	mfs := builtinSkillsMapFS(t)
	raw := string(mfs["skills/do-task.md"].Data)
	mutated := strings.Replace(raw, "title: 做 task", "title: 做 task（改）", 1)
	mutated = strings.Replace(mutated, "description: 按 Brief 做 task，自检后交回先写没做到和没验证的 Handback。", "description: 改过的描述", 1)
	mutated = strings.Replace(mutated, "defaultRoles: [niuma]", "defaultRoles: [niuma, cos]", 1)
	if mutated == raw {
		t.Fatalf("mutation did not apply")
	}
	mfs["skills/do-task.md"] = &fstest.MapFile{Data: []byte(mutated)}
	chatRaw := string(mfs["skills/chat-requirements.md"].Data)
	chatOrder := strings.Replace(chatRaw, "order: 1", "order: 100", 1)
	if chatOrder == chatRaw {
		t.Fatalf("order mutation did not apply")
	}
	mfs["skills/chat-requirements.md"] = &fstest.MapFile{Data: []byte(chatOrder)}
	metas, _, err = parseBuiltinSkillsFS(mfs)
	if err != nil {
		t.Fatalf("parse mutated FS: %v", err)
	}
	if ids := builtinSkillIDsFrom(metas); ids[len(ids)-1] != "chat-requirements" {
		t.Fatalf("mutated order: last id = %q, want chat-requirements", ids[len(ids)-1])
	}
	if got := roleDefaultSkillIDs(metas, shared.RoleCoS); !containsString(got, "do-task") {
		t.Fatalf("mutated defaultRoles: DefaultCoS = %v, want do-task included", got)
	}
	var doTaskMeta BuiltinSkillMeta
	for _, m := range metas {
		if m.ID == "do-task" {
			doTaskMeta = m
		}
	}
	if doTaskMeta.Title != "做 task（改）" || doTaskMeta.Description != "改过的描述" {
		t.Fatalf("mutated meta = %+v", doTaskMeta)
	}

	// Missing/invalid frontmatter fails loudly (no hard-coded fallback).
	for name, mutate := range map[string]func(string) string{
		"missing frontmatter": func(s string) string {
			return strings.Join(strings.SplitN(s, "---\n", 3)[2:], "")
		},
		"missing description": func(s string) string {
			return strings.Replace(s, "description: 按 Brief 做 task，自检后交回先写没做到和没验证的 Handback。\n", "", 1)
		},
		"unknown role": func(s string) string {
			return strings.Replace(s, "defaultRoles: [niuma]", "defaultRoles: [boss]", 1)
		},
		"duplicate order": func(s string) string {
			return strings.Replace(s, "order: 9", "order: 1", 1)
		},
		"id/filename mismatch": func(s string) string {
			return strings.Replace(s, "id: do-task", "id: do-task-renamed", 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			bad := builtinSkillsMapFS(t)
			raw := string(bad["skills/do-task.md"].Data)
			out := mutate(raw)
			if out == raw {
				t.Fatalf("mutation %q did not change the file", name)
			}
			bad["skills/do-task.md"] = &fstest.MapFile{Data: []byte(out)}
			if _, _, perr := parseBuiltinSkillsFS(bad); perr == nil {
				t.Fatalf("parseBuiltinSkillsFS accepted %s", name)
			}
		})
	}
}
