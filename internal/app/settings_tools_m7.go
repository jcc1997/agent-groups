package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
)

// ----- M7 management surface (B3): settings_get / settings_update (secretary only) -----
//
// Mirrors GET/PATCH /api/v1/settings for the secretary's boss-level MCP surface.
// Ordinary settings only: API keys / tokens / credentials are never part of
// config.toml, are never returned by settings_get and are rejected by
// settings_update before any write happens. The write goes through
// UpdateSettingsBy (merge-patch, atomic save, onboarding secretary gate,
// audit actor=secretary / delegated_by=boss derived server-side).

func registerSettingsTools() {
	registerTool("settings_get", "读取实例设置（config.toml；server/delivery/autogit 等普通设置，永不含密钥/token）。仅 secretary 可调用。", `{
		"type":"object","properties":{},"additionalProperties":false}`, toolSettingsGet)

	registerTool("settings_update", "更新实例设置（JSON merge-patch，与 PATCH /api/v1/settings 同形；如 onboarding.completed、autogit、server/delivery 等）。禁止密钥/token 字段；旧 [prompts] role_* 自 M9 起忽略。仅 secretary 可调用。", `{
		"type":"object","properties":{
			"patch":{"type":"object","description":"可选：显式包裹的 settings merge-patch；也可直接把顶层设置字段平铺传入（如 onboarding / server / delivery / autogit）"}
		},"additionalProperties":true}`, toolSettingsUpdate)
}

func toolSettingsGet(ctx context.Context, a *App, agentID string, _ json.RawMessage) (any, error) {
	if _, err := loadSecretaryActor(ctx, a, agentID); err != nil {
		return nil, err
	}
	cfg, err := a.Settings()
	if err != nil {
		return nil, err
	}
	return map[string]any{"settings": cfg, "settingsPath": a.SettingsPath()}, nil
}

// forbiddenSettingsField walks a settings patch and returns the first field
// path whose key looks like a credential (API key/token/secret/password...).
// Only keys are inspected — prompt bodies may legitimately mention "token".
func forbiddenSettingsField(raw map[string]json.RawMessage, prefix string) string {
	for key, value := range raw {
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		if looksLikeCredentialKey(key) {
			return path
		}
		// Values are untrusted JSON; recurse into nested objects and arrays of
		// objects to catch e.g. {"auth":{"apiKey":"..."}}.
		var nested map[string]json.RawMessage
		if err := json.Unmarshal(value, &nested); err == nil {
			if hit := forbiddenSettingsField(nested, path); hit != "" {
				return hit
			}
			continue
		}
		var list []json.RawMessage
		if err := json.Unmarshal(value, &list); err == nil {
			for _, item := range list {
				var obj map[string]json.RawMessage
				if json.Unmarshal(item, &obj) == nil {
					if hit := forbiddenSettingsField(obj, path); hit != "" {
						return hit
					}
				}
			}
		}
	}
	return ""
}

// splitKeyWords splits a settings key into lowercase words on separators and
// camelCase boundaries (apiKey -> [api key], roleSecretary -> [role secretary]).
func splitKeyWords(key string) []string {
	runes := []rune(key)
	out := make([]string, 0, 3)
	start := 0
	flush := func(end int) {
		if end > start {
			out = append(out, strings.ToLower(string(runes[start:end])))
		}
		start = end
	}
	for i, r := range runes {
		switch {
		case r == '_' || r == '-' || r == '.' || r == ' ' || r == '/':
			flush(i)
			start = i + 1
		case r >= 'A' && r <= 'Z' && i > start:
			prev := runes[i-1]
			nextLower := i+1 < len(runes) && runes[i+1] >= 'a' && runes[i+1] <= 'z'
			if (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') || nextLower {
				flush(i)
			}
		}
	}
	flush(len(runes))
	return out
}

// looksLikeCredentialKey reports whether a settings field name looks like a
// credential (API key / token / password / secret...). Word-based matching
// keeps legitimate names such as prompts.roleSecretary (words: role, secretary)
// while still catching apiKey / api_key / accessToken / credentials.password.
func looksLikeCredentialKey(key string) bool {
	for _, word := range splitKeyWords(strings.TrimSpace(key)) {
		switch word {
		case "token", "tokens", "secret", "secrets", "password", "passwords", "passwd",
			"passphrase", "apikey", "apikeys", "credential", "credentials",
			"authorization", "auth", "bearer", "cookie", "cookies",
			"key", "keys", "jwt", "privatekey", "accesskey", "clientsecret", "sessionkey":
			return true
		}
	}
	return false
}

func toolSettingsUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	actor, err := loadSecretaryActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil, shared.BadArg("settings patch is required")
	}
	var args map[string]json.RawMessage
	if jerr := json.Unmarshal(raw, &args); jerr != nil {
		return nil, shared.BadArg("settings patch must be a JSON object")
	}
	// Tolerate an explicit {"patch": {...}} wrapper: both
	// {"prompts":{"roleSecretary":"..."}} and {"patch":{"prompts":{...}}} work.
	if rawPatch, has := args["patch"]; has && len(args) == 1 {
		var inner map[string]json.RawMessage
		if jerr := json.Unmarshal(rawPatch, &inner); jerr != nil {
			return nil, shared.BadArg("patch must be a JSON object")
		}
		args = inner
	}
	if len(args) == 0 {
		return nil, shared.BadArg("settings patch is required")
	}
	if field := forbiddenSettingsField(args, ""); field != "" {
		return nil, shared.BadArg("settings_update does not accept credential fields: " + field).
			WithHint("API keys/tokens are not ordinary settings; configure them outside settings_update")
	}
	patch, merr := json.Marshal(args)
	if merr != nil {
		return nil, shared.InternalErr("encode settings patch")
	}
	cfg, restartRequired, uerr := a.UpdateSettingsBy(ctx, actor.ID, patch)
	if uerr != nil {
		return nil, uerr
	}
	return map[string]any{"settings": cfg, "restartRequired": restartRequired}, nil
}
