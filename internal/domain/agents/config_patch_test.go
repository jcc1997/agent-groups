package agents

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestNormalizeConfigPatchStrictAndAliases(t *testing.T) {
	raw, derr := NormalizeConfigPatch(json.RawMessage(
		`{"projectId":"proj_1","inherit":false,"permissions":{"networkAccess":false,"allowWorkspaceOps":true}}`))
	if derr != nil {
		t.Fatalf("normalize valid patch: %v", derr)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode normalized patch: %v", err)
	}
	if string(out["defaultProjectId"]) != `"proj_1"` {
		t.Fatalf("projectId alias = %s, want mapped to defaultProjectId", out["defaultProjectId"])
	}
	if string(out["inheritLeaderConfig"]) != `false` {
		t.Fatalf("inherit alias = %s, want mapped to inheritLeaderConfig", out["inheritLeaderConfig"])
	}
	for _, alias := range []string{"projectId", "inherit"} {
		if _, has := out[alias]; has {
			t.Fatalf("normalized patch kept alias %q: %s", alias, raw)
		}
	}

	for _, tc := range []struct {
		name  string
		patch string
		want  string
	}{
		{"unknown top-level", `{"bogus":1}`, "unknown config field(s): bogus"},
		{"unknown permission key", `{"permissions":{"max_niuma":3}}`, "unknown permissions field(s): max_niuma"},
		{"alias conflict", `{"projectId":"p1","defaultProjectId":"p2"}`, "both projectId and defaultProjectId"},
		{"permissions not object", `{"permissions":"yes"}`, "permissions must be a JSON object"},
		{"not object", `[1,2]`, "config patch must be a JSON object"},
		{"identity field role", `{"role":"cos"}`, "unknown config field(s): role"},
		{"identity field leaderId", `{"leaderId":"x"}`, "unknown config field(s): leaderId"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NormalizeConfigPatch(json.RawMessage(tc.patch))
			if err == nil {
				t.Fatalf("NormalizeConfigPatch(%s) succeeded, want BAD_ARG", tc.patch)
			}
			if err.Code != shared.CodeBadArg {
				t.Fatalf("NormalizeConfigPatch(%s) code = %s, want BAD_ARG", tc.patch, err.Code)
			}
			if !strings.Contains(err.Message, tc.want) {
				t.Fatalf("NormalizeConfigPatch(%s) message = %q, want containing %q", tc.patch, err.Message, tc.want)
			}
		})
	}
}

func TestMergeConfigPreservesUnknownAndMigratesLegacyAliases(t *testing.T) {
	base := json.RawMessage(`{"projectId":"proj_legacy","inherit":false,"futureField":{"keep":true},"model":"m1"}`)
	after, derr := MergeConfig(base, json.RawMessage(`{"prompt":"p"}`))
	if derr != nil {
		t.Fatalf("merge patch: %v", derr)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(after, &out); err != nil {
		t.Fatalf("decode merged: %v", err)
	}
	if string(out["defaultProjectId"]) != `"proj_legacy"` {
		t.Fatalf("legacy projectId not migrated: %s", after)
	}
	if string(out["inheritLeaderConfig"]) != `false` {
		t.Fatalf("legacy inherit not migrated: %s", after)
	}
	for _, alias := range []string{"projectId", "inherit"} {
		if _, has := out[alias]; has {
			t.Fatalf("merged config kept legacy alias %q: %s", alias, after)
		}
	}
	if string(out["futureField"]) != `{"keep":true}` {
		t.Fatalf("unknown stored field dropped: %s", after)
	}
	if string(out["model"]) != `"m1"` || string(out["prompt"]) != `"p"` {
		t.Fatalf("merged fields = %s", after)
	}

	if _, err := MergeConfig(base, json.RawMessage(`{"bogus":1}`)); err == nil || err.Code != shared.CodeBadArg {
		t.Fatalf("MergeConfig unknown patch key = %v, want BAD_ARG", err)
	}
}

func TestMergeConfigPermissionsDeepMergeAndAliasCanonicalization(t *testing.T) {
	base := json.RawMessage(`{"model":"m1","permissions":{"allowCreateNiuma":false,"maxNiuma":5,"networkAccess":false}}`)

	// AG-04: a partial permissions patch must keep sibling permission switches.
	after, derr := MergeConfig(base, json.RawMessage(`{"permissions":{"maxNiuma":3}}`))
	if derr != nil {
		t.Fatalf("merge partial permissions: %v", derr)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(after, &out); err != nil {
		t.Fatalf("decode merged config: %v", err)
	}
	var perms map[string]json.RawMessage
	if err := json.Unmarshal(out["permissions"], &perms); err != nil {
		t.Fatalf("decode merged permissions: %v", err)
	}
	if string(perms["maxNiuma"]) != `3` {
		t.Fatalf("maxNiuma = %s, want 3", perms["maxNiuma"])
	}
	if string(perms["allowCreateNiuma"]) != `false` {
		t.Fatalf("allowCreateNiuma sibling lost by shallow merge: %s", out["permissions"])
	}
	if string(perms["networkAccess"]) != `false` {
		t.Fatalf("networkAccess sibling lost by shallow merge: %s", out["permissions"])
	}
	if string(out["model"]) != `"m1"` {
		t.Fatalf("model = %s, want preserved m1", out["model"])
	}

	// A null permission value removes only that switch and keeps the siblings.
	after, derr = MergeConfig(after, json.RawMessage(`{"permissions":{"networkAccess":null}}`))
	if derr != nil {
		t.Fatalf("merge null permission: %v", derr)
	}
	out = nil
	if err := json.Unmarshal(after, &out); err != nil {
		t.Fatalf("decode merged config: %v", err)
	}
	perms = nil
	if err := json.Unmarshal(out["permissions"], &perms); err != nil {
		t.Fatalf("decode merged permissions: %v", err)
	}
	if _, has := perms["networkAccess"]; has {
		t.Fatalf("networkAccess should be removed by null: %s", out["permissions"])
	}
	if string(perms["allowCreateNiuma"]) != `false` || string(perms["maxNiuma"]) != `3` {
		t.Fatalf("siblings lost on null permission: %s", out["permissions"])
	}

	// Legacy UI permission aliases are canonicalized on write so they actually
	// take effect even when the canonical key already exists in the stored config.
	after, derr = MergeConfig(after, json.RawMessage(`{"permissions":{"allowNetwork":true}}`))
	if derr != nil {
		t.Fatalf("merge permission alias: %v", derr)
	}
	out = nil
	if err := json.Unmarshal(after, &out); err != nil {
		t.Fatalf("decode merged config: %v", err)
	}
	perms = nil
	if err := json.Unmarshal(out["permissions"], &perms); err != nil {
		t.Fatalf("decode merged permissions: %v", err)
	}
	if string(perms["networkAccess"]) != `true` {
		t.Fatalf("allowNetwork alias did not set canonical networkAccess: %s", out["permissions"])
	}
	if string(perms["allowNetwork"]) != `true` {
		t.Fatalf("allowNetwork alias mirror missing/mismatched: %s", out["permissions"])
	}
	// A later canonical write clears a stale alias sibling.
	after, derr = MergeConfig(after, json.RawMessage(`{"permissions":{"networkAccess":false}}`))
	if derr != nil {
		t.Fatalf("merge canonical permission: %v", derr)
	}
	out = nil
	if err := json.Unmarshal(after, &out); err != nil {
		t.Fatalf("decode merged config: %v", err)
	}
	perms = nil
	if err := json.Unmarshal(out["permissions"], &perms); err != nil {
		t.Fatalf("decode merged permissions: %v", err)
	}
	if string(perms["networkAccess"]) != `false` {
		t.Fatalf("canonical networkAccess = %s, want false", perms["networkAccess"])
	}
	if _, has := perms["allowNetwork"]; has {
		t.Fatalf("canonical write kept stale alias allowNetwork: %s", out["permissions"])
	}

	// Setting both the alias and canonical name in one patch is ambiguous.
	if _, err := NormalizeConfigPatch(json.RawMessage(`{"permissions":{"networkAccess":true,"allowNetwork":false}}`)); err == nil {
		t.Fatalf("NormalizeConfigPatch alias conflict succeeded, want BAD_ARG")
	} else if err.Code != shared.CodeBadArg || !strings.Contains(err.Message, "both networkAccess and allowNetwork") {
		t.Fatalf("NormalizeConfigPatch alias conflict = %v, want BAD_ARG naming both keys", err)
	}

	// permissions: null still clears the whole permissions object.
	after, derr = MergeConfig(base, json.RawMessage(`{"permissions":null}`))
	if derr != nil {
		t.Fatalf("merge null permissions: %v", derr)
	}
	out = nil
	if err := json.Unmarshal(after, &out); err != nil {
		t.Fatalf("decode merged config: %v", err)
	}
	if _, has := out["permissions"]; has {
		t.Fatalf("permissions should be removed by top-level null: %s", after)
	}
}

func TestDecodeTolerantOfLegacyAliasesAndUnknownFields(t *testing.T) {
	cfg, derr := Decode(json.RawMessage(`{"projectId":"proj_old","inherit":false,"futureField":1}`))
	if derr != nil {
		t.Fatalf("decode legacy config: %v", derr)
	}
	if cfg.DefaultProjectID != "proj_old" {
		t.Fatalf("Decode legacy projectId = %q, want proj_old", cfg.DefaultProjectID)
	}
	if cfg.InheritLeaderConfig == nil || *cfg.InheritLeaderConfig {
		t.Fatalf("Decode legacy inherit = %v, want false", cfg.InheritLeaderConfig)
	}

	// Canonical fields win over legacy aliases when both are present.
	cfg, derr = Decode(json.RawMessage(`{"defaultProjectId":"proj_new","projectId":"proj_old","inheritLeaderConfig":true,"inherit":false}`))
	if derr != nil {
		t.Fatalf("decode canonical config: %v", derr)
	}
	if cfg.DefaultProjectID != "proj_new" || cfg.InheritLeaderConfig == nil || !*cfg.InheritLeaderConfig {
		t.Fatalf("Decode canonical precedence = %q/%v", cfg.DefaultProjectID, cfg.InheritLeaderConfig)
	}
}
