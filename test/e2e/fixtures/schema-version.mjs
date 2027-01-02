// Independent contract for both /meta and SQLite PRAGMA user_version.
// Bump this together with the migration (guarded by
// internal/infra/sqlite/schema_version_fixture_test.go).
export const EXPECTED_SCHEMA_VERSION = 109;
