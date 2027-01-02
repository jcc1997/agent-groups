package sqlite

import (
	"os"
	"regexp"
	"strconv"
	"testing"
)

// TestE2ESchemaVersionFixtureMatchesLatestVersion guards the e2e contract
// fixture against drift: the e2e specs read EXPECTED_SCHEMA_VERSION from the
// fixture, so bumping the migration without updating the fixture would only
// fail in release verify (e2e) instead of in pr-gate.
func TestE2ESchemaVersionFixtureMatchesLatestVersion(t *testing.T) {
	const fixturePath = "../../../test/e2e/fixtures/schema-version.mjs"
	src, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read %s: %v", fixturePath, err)
	}
	matches := regexp.MustCompile(`EXPECTED_SCHEMA_VERSION\s*=\s*(\d+)`).FindAllSubmatch(src, -1)
	if len(matches) != 1 {
		t.Fatalf("%s: want exactly 1 EXPECTED_SCHEMA_VERSION assignment, found %d", fixturePath, len(matches))
	}
	got, err := strconv.Atoi(string(matches[0][1]))
	if err != nil {
		t.Fatalf("%s: parse EXPECTED_SCHEMA_VERSION: %v", fixturePath, err)
	}
	if got != LatestVersion {
		t.Fatalf("e2e schema version fixture drifted: EXPECTED_SCHEMA_VERSION = %d, LatestVersion = %d — migration 改了就必须同步 e2e fixture %s", got, LatestVersion, fixturePath)
	}
}
