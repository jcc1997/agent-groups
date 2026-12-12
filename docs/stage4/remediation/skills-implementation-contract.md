# Skills v2 implementation contract (Stage 4)

Status: implemented 2026-12-12 (DB v4 + HTTP/MCP + hot reload + frontend + E2E T5); lead owns this file.
Related requirements: `docs/stage1/17-agent-configuration.md` §3/§6/§7, `docs/stage1/21-open-decisions.md` B6–B13, `docs/stage1/22-skills-and-prompt-requirements.md`.

## 1. Product behavior

- One **shared** skill repository. Human (boss) manages every entry; a leader may manage only entries it created.
- Each leader independently selects skills from the shared repo. Leader selections are configured by the boss (HTTP config PATCH); leader cannot change its own selection.
- A leader selects skills for its niuma at creation (`worker_spawn`) and may change them later (`worker_config`); this applies without a manual agent restart ("hot reload": app reloads the running niuma internally).
- No inheritance between leader and niuma; skills are not shared through config inheritance.
- Deleting a skill is allowed. Agents that still reference the deleted id simply skip it when their prompt is next resolved; they are not blocked.
- Skill body is Markdown. Disabled skills are not injected and cannot be newly selected.
- All repository mutations are audited.

## 2. DB (append-only v4)

```sql
CREATE TABLE IF NOT EXISTS skills (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL DEFAULT 'platform',       -- boss | agent id | platform
  created_by_kind TEXT NOT NULL DEFAULT 'platform',  -- boss | leader | platform
  default_selected INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_skills_created_by ON skills(created_by_kind, created_by);
```

- `schema_v4.sql`, migration v4, `LatestVersion = 4`.
- Seed the 8 platform skills from `agents.BuiltinSkills` + `agents.SkillContent` when a fresh DB reaches v4. Seed `default_selected=1` for platform-model, boss-alignment, team-delivery, task-execution, team-roles; `0` for the other three. `created_by='platform'`, `created_by_kind='platform'`.
- Migration must not break v1–v3 fixtures; update migration test expectations.

## 3. Shared types / ports

`internal/domain/shared`:
```go
type Skill struct {
  ID, Name, Description, Body string
  CreatedBy, CreatedByKind string
  DefaultSelected, Enabled bool
  CreatedAt, UpdatedAt string
}
```
`internal/domain/ports.Queries` additions:
```go
ListSkills(ctx context.Context, q string, includeDisabled bool) ([]shared.Skill, error)
GetSkill(ctx context.Context, id string) (shared.Skill, bool, error)
SkillsByIDs(ctx context.Context, ids []string) ([]shared.Skill, error)
CreateSkill(ctx context.Context, s shared.Skill) error
UpdateSkill(ctx context.Context, id, name, description, body string, defaultSelected, enabled bool, updatedAt string) error
DeleteSkill(ctx context.Context, id string) error
```
Implement in `internal/infra/sqlite` (`skills.go`). Use `InsertAudit(actor, "skill.create|skill.update|skill.delete", id, detailJSON, now)`.

## 4. HTTP API (boss token)

- `GET /api/v1/skills?q=&includeDisabled=1` → `{skills:[]}`
- `POST /api/v1/skills` body `{slug,name,description,body,defaultSelected?,enabled?}` → `{skill}`
- `GET /api/v1/skills/{id}` → `{skill}`
- `PATCH /api/v1/skills/{id}` body partial same fields → `{skill}`
- `DELETE /api/v1/skills/{id}` → `{ok:true}`
- Validation: slug `^[a-z0-9]+(-[a-z0-9]+)*$`, name/body required; duplicate slug → `CONFLICT`; unknown id → `NOT_FOUND`; boss can edit all.

## 5. MCP tools (leader only)

Add to `internal/app/tools.go` or `team.go` registration:
- `skill_list{q?,includeDisabled?}` → `{skills}`（紧凑摘要）
- `skill_get{id}` → `{skill}`（完整正文）
- `skill_create{slug,name,description,body,defaultSelected?,enabled?}` → `{skill}`
- `skill_update{id,name?,description?,body?,defaultSelected?,enabled?}` → `{skill}`
- `skill_delete{id}` → `{ok:true}`
Leader may update/delete only skills whose `created_by_kind='leader'` and `created_by=agentID`; otherwise `TOOL_FORBIDDEN`. Boss HTTP bypasses this check.
`worker_spawn`/`worker_config` `skills` ids are validated against enabled repo entries; unknown/disabled → `BAD_ARG`.

## 6. App behavior

- `Validate` in `domain/agents` no longer hardcodes built-in ids. App validates requested ids via `SkillsByIDs`; new selections must be enabled.
- `EffectiveNiuma` must not union leader skills. Leader layer applies non-skill fields only; niuma's own `skills` wins. Keep `customSkills` fields for old rows but stop rendering/using them (legacy migration can ignore).
- `effectiveConfigFor` hydrates `Effective.Skills` with repo rows (id/title/name/content=body); missing id is skipped; disabled entries are skipped.
- `buildAgentSpec`/`FinalInstructions` inject only hydrated, enabled skill bodies. `skills.json` remains audit.
- Default selection: `CreateLeader` with empty `skills` uses repo `default_selected=true AND enabled=1`; explicit list is validated.
- `UpdateAgentConfig` and `worker_config` PATCH skills: validate before commit; after commit, if the agent is a running niuma, **reload it**: stop then start with the new config (preserve session id), publish status; return `hotReloaded:true` or a warning. Do not reload leaders (boss config change is read at next start; config UI already says next dialogue).
- Deleting a skill does not mutate agent configs; prompt resolution skips missing ids. UI may show stale ids as missing.

## 7. Frontend

- API: `web/src/api/skills.ts` with list/get/create/update/delete.
- `SettingsPage.vue` add "Skills 仓库": list + search + detail editor (Markdown edit/preview), create/edit/enable/default/delete; no leader selector.
- `LeaderConfigPanel.vue`: replace preset/custom skill UI with shared repo checkboxes; save PATCH `skills`; inherited markers must not include `skills`; no preset button.
- `CreateWorkerDialog.vue`: allow leader to choose niuma skills from repo; no "inherit skills" copy.
- `Create leader` flow (`SetupPage`/create dialog): default-check repo `defaultSelected` skills; user can change.
- Niuma config after creation: edit skills, save, show "已热更" when API returns hotReloaded; otherwise "下一次启动生效".
- Markdown renderer: local minimal renderer (no new dependency) or shared `web/src/lib/markdown.ts`.

## 8. Write scopes / coordination

| Owner | Scope |
|---|---|
| backend | `internal/domain/{shared,ports,agents}`, `internal/infra/sqlite`, `internal/app/{skills.go,agents.go,agent_view.go,team.go,tools.go}`, `internal/hub/{server.go,handlers.go}`, backend tests |
| runtime | `internal/runtime` (only if reload needs changes), runtime tests/docs; read backend interfaces first |
| frontend | `web/src/**`, frontend E2E selectors |
| lead | contract, migration integration, docs/as-built/review, E2E, final gates |

Never commit from subagents. Lead runs `make check`, `make e2e`, commits.

## 9. Acceptance

- `make check` green.
- E2E (new `16-skills.spec.mjs`): boss creates/edits/deletes repo skill; leader config selects different skills than another leader; leader creates niuma with skills; worker_config changes niuma skills and prompt artifacts/next turn reflect it; deleted skill is skipped.
- Existing 16 E2E cases remain green.
- Docs D2/D3/D4/D6 as-built + review 24/flows/38 + gap register updated.
