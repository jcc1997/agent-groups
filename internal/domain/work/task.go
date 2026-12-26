package work

import (
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
)

// ParseDependsOnIDs decodes tasks.depends_on (a JSON array of task ids) into
// the read projection. Legacy bad/empty values are tolerated as no
// dependencies instead of failing reads.
func ParseDependsOnIDs(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// EncodeDependsOnIDs stores normalized dependency ids as the legacy JSON
// string column keeps compatibility with old rows and clients.
func EncodeDependsOnIDs(ids []string) string {
	clean := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" {
			clean = append(clean, id)
		}
	}
	if len(clean) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

// ValidateTaskDependsOnShape validates the dependency list shape (empty ids
// and duplicates); existence, same-project and self-dependency checks need
// storage and live in the application layer.
func ValidateTaskDependsOnShape(ids []string) ([]string, *shared.Error) {
	clean := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, shared.BadArg("dependsOn cannot contain an empty task id")
		}
		if seen[id] {
			return nil, shared.BadArg("dependsOn contains duplicate task id " + strconvQuote(id))
		}
		seen[id] = true
		clean = append(clean, id)
	}
	return clean, nil
}

// ValidateTaskFieldLengths validates the optional task text fields (legacy
// description plus completionCriteria and brief).
func ValidateTaskFieldLengths(description, completionCriteria, brief string) *shared.Error {
	if len(description) > DescriptionMaxLen {
		return shared.BadArg("description is too long")
	}
	if len(completionCriteria) > DescriptionMaxLen {
		return shared.BadArg("completionCriteria is too long")
	}
	if len(brief) > DescriptionMaxLen {
		return shared.BadArg("brief is too long")
	}
	return nil
}
