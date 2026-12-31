package sqlite

import (
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

type fileSig struct {
	mode  fs.FileMode
	size  int64
	mtime time.Time
	hash  string
}

func snapshotDir(t *testing.T, dir string) map[string]fileSig {
	t.Helper()
	out := map[string]fileSig{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		sig := fileSig{mode: info.Mode(), size: info.Size(), mtime: info.ModTime()}
		if info.Mode().IsRegular() {
			raw, rerr := os.ReadFile(path)
			if rerr != nil {
				sig.hash = "<unreadable>"
			} else {
				sum := sha256.Sum256(raw)
				sig.hash = hex.EncodeToString(sum[:])
			}
		}
		out[rel] = sig
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot dir %s: %v", dir, err)
	}
	return out
}

func snapshotDiff(before, after map[string]fileSig) []string {
	var out []string
	for k, b := range before {
		a, ok := after[k]
		if !ok {
			out = append(out, "removed "+k)
			continue
		}
		if a != b {
			out = append(out, "changed "+k)
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			out = append(out, "added "+k)
		}
	}
	sort.Strings(out)
	return out
}

func buildLegacyDBFromSQL(t *testing.T, fixture string) string {
	t.Helper()
	dir := t.TempDir()
	raw, err := sql.Open("sqlite", filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	raw.SetMaxOpenConns(1)
	script, err := os.ReadFile(filepath.Join("testdata", fixture))
	if err != nil {
		raw.Close()
		t.Fatalf("read fixture %s: %v", fixture, err)
	}
	for _, stmt := range splitStatements(string(script)) {
		if _, err := raw.Exec(stmt); err != nil {
			raw.Close()
			t.Fatalf("exec fixture %s: %v", fixture, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw sqlite: %v", err)
	}
	return dir
}

func headerUserVersion(t *testing.T, dbPath string) int {
	t.Helper()
	raw, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("read %s: %v", dbPath, err)
	}
	if len(raw) < 100 || string(raw[:16]) != "SQLite format 3\x00" {
		t.Fatalf("%s has no SQLite header", dbPath)
	}
	return int(binary.BigEndian.Uint32(raw[60:64]))
}

func TestRefusesLegacyFixturesUntouched(t *testing.T) {
	cases := []struct {
		name    string
		fixture string
		version int
	}{
		{name: "v1", fixture: "legacy_v1.sql", version: 1},
		{name: "v12", fixture: "legacy_v12.sql", version: 12},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := buildLegacyDBFromSQL(t, tc.fixture)
			dbPath := filepath.Join(dir, "hub.db")
			if got := headerUserVersion(t, dbPath); got != tc.version {
				t.Fatalf("fixture user_version = %d, want %d", got, tc.version)
			}
			before := snapshotDir(t, dir)

			err := CheckDataDir(dir)
			var ref *RefusalError
			if !errors.As(err, &ref) {
				t.Fatalf("CheckDataDir error = %v, want *RefusalError", err)
			}
			for _, want := range []string{"这是旧版数据，新版不能用", "请先备份", "--data-dir", dir, "未改动"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("CheckDataDir message %q missing %q", err.Error(), want)
				}
			}
			if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
				t.Fatalf("CheckDataDir changed data dir: %v", diff)
			}
			if _, statErr := os.Stat(dir + "-node"); !errors.Is(statErr, fs.ErrNotExist) {
				t.Fatalf("sibling -node touched: %v", statErr)
			}

			_, err = Open(dbPath)
			if !errors.As(err, &ref) {
				t.Fatalf("Open error = %v, want *RefusalError", err)
			}
			if !strings.Contains(err.Error(), "这是旧版数据，新版不能用") || !strings.Contains(err.Error(), dbPath) {
				t.Fatalf("Open refusal message = %q", err.Error())
			}
			if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
				t.Fatalf("Open changed data dir: %v", diff)
			}
		})
	}
}

// TestRefusesWALOnlyLegacyDatabase simulates an old hub that crashed with the
// current pages (including user_version) only in hub.db-wal: the main header
// still says 0.
func TestRefusesWALOnlyLegacyDatabase(t *testing.T) {
	staging := t.TempDir()
	stageDB := filepath.Join(staging, "hub.db")
	raw, err := sql.Open("sqlite", "file:"+stageDB+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open staging: %v", err)
	}
	raw.SetMaxOpenConns(1)
	for _, stmt := range []string{
		`CREATE TABLE deliveries (id TEXT PRIMARY KEY, failure_class TEXT)`,
		`INSERT INTO deliveries (id) VALUES ('dlv_old')`,
		`PRAGMA user_version = 12`,
	} {
		if _, err := raw.Exec(stmt); err != nil {
			raw.Close()
			t.Fatalf("stage exec %q: %v", stmt, err)
		}
	}
	walInfo, err := os.Stat(stageDB + "-wal")
	if err != nil || walInfo.Size() == 0 {
		raw.Close()
		t.Fatalf("staging wal missing/empty: info=%v err=%v", walInfo, err)
	}
	if got := headerUserVersion(t, stageDB); got != 0 {
		raw.Close()
		t.Fatalf("staging main header user_version = %d, want 0 (WAL only)", got)
	}

	dir := t.TempDir()
	if err := copyFile(stageDB, filepath.Join(dir, "hub.db")); err != nil {
		raw.Close()
		t.Fatalf("copy db: %v", err)
	}
	if err := copyFile(stageDB+"-wal", filepath.Join(dir, "hub.db-wal")); err != nil {
		raw.Close()
		t.Fatalf("copy wal: %v", err)
	}
	raw.Close()

	before := snapshotDir(t, dir)
	err = CheckDataDir(dir)
	var ref *RefusalError
	if !errors.As(err, &ref) {
		t.Fatalf("CheckDataDir error = %v, want *RefusalError", err)
	}
	if !strings.Contains(err.Error(), "这是旧版数据，新版不能用") || !strings.Contains(err.Error(), dir) {
		t.Fatalf("refusal message = %q", err.Error())
	}
	if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
		t.Fatalf("CheckDataDir changed WAL dir: %v", diff)
	}
	if _, err := Open(filepath.Join(dir, "hub.db")); !errors.As(err, &ref) {
		t.Fatalf("Open error = %v, want *RefusalError", err)
	}
	if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
		t.Fatalf("Open changed WAL dir: %v", diff)
	}
}

// A live new-format database may also have its header version only in WAL
// until the first checkpoint; the version check must still allow it.
func TestAllowsNewFormatWithWAL(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := CheckDataDir(dir); err != nil {
		t.Fatalf("CheckDataDir on open new DB: %v", err)
	}
}

func TestRefusesNewerVersionUntouched(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "hub.db")
	futureVersion := LatestVersion + 1
	future := []migration{{version: futureVersion, name: "future", sql: "CREATE TABLE future (id TEXT);"}}
	db, err := openWithMigrations(dbPath, future)
	if err != nil {
		t.Fatalf("create future DB: %v", err)
	}
	_ = db.Close()
	if got := headerUserVersion(t, dbPath); got != futureVersion {
		t.Fatalf("future DB user_version = %d, want %d", got, futureVersion)
	}
	before := snapshotDir(t, dir)

	err = CheckDataDir(dir)
	var ref *RefusalError
	if !errors.As(err, &ref) {
		t.Fatalf("CheckDataDir error = %v, want *RefusalError", err)
	}
	for _, want := range []string{
		fmt.Sprintf("v%d", futureVersion),
		fmt.Sprintf("比当前程序支持的 v%d 新", LatestVersion),
		dir,
		"未改动",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("CheckDataDir message %q missing %q", err.Error(), want)
		}
	}
	if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
		t.Fatalf("CheckDataDir changed newer dir: %v", diff)
	}
	if _, err := Open(dbPath); !errors.As(err, &ref) {
		t.Fatalf("Open error = %v, want *RefusalError", err)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("比当前程序支持的 v%d 新", LatestVersion)) {
		t.Fatalf("Open message = %q", err.Error())
	}
	if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
		t.Fatalf("Open changed newer dir: %v", diff)
	}
}

func TestOpenRejectsNewerSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	futureVersion := LatestVersion + 1
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, futureVersion)); err != nil {
		t.Fatalf("bump user_version to %d: %v", futureVersion, err)
	}
	_ = db.Close()
	_, err = Open(path)
	var ref *RefusalError
	if !errors.As(err, &ref) {
		t.Fatalf("Open error = %v, want *RefusalError", err)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("比当前程序支持的 v%d 新", LatestVersion)) {
		t.Fatalf("unexpected newer-version error: %v", err)
	}
}

func TestRefusesInvalidDatabaseUntouched(t *testing.T) {
	t.Run("garbage file", func(t *testing.T) {
		dir := t.TempDir()
		content := strings.Repeat("not a sqlite database ", 16)
		if err := os.WriteFile(filepath.Join(dir, "hub.db"), []byte(content), 0o600); err != nil {
			t.Fatalf("write bogus db: %v", err)
		}
		before := snapshotDir(t, dir)
		err := CheckDataDir(dir)
		var ref *RefusalError
		if !errors.As(err, &ref) || !strings.Contains(err.Error(), "不是有效的 SQLite 数据库") || !strings.Contains(err.Error(), "未改动") {
			t.Fatalf("CheckDataDir error = %v, want invalid SQLite refusal", err)
		}
		if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
			t.Fatalf("CheckDataDir changed invalid dir: %v", diff)
		}
		if _, err := Open(filepath.Join(dir, "hub.db")); !errors.As(err, &ref) {
			t.Fatalf("Open error = %v, want *RefusalError", err)
		}
		if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
			t.Fatalf("Open changed invalid dir: %v", diff)
		}
	})
	t.Run("short file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "hub.db"), []byte("SQLite"), 0o600); err != nil {
			t.Fatalf("write short db: %v", err)
		}
		before := snapshotDir(t, dir)
		err := CheckDataDir(dir)
		var ref *RefusalError
		if !errors.As(err, &ref) || !strings.Contains(err.Error(), "不是有效的 SQLite 数据库") {
			t.Fatalf("CheckDataDir error = %v, want invalid SQLite refusal", err)
		}
		if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
			t.Fatalf("CheckDataDir changed short dir: %v", diff)
		}
	})
	t.Run("zero-size with non-empty wal", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "hub.db"), nil, 0o600); err != nil {
			t.Fatalf("write empty db: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "hub.db-wal"), []byte("not a wal"), 0o600); err != nil {
			t.Fatalf("write bogus wal: %v", err)
		}
		before := snapshotDir(t, dir)
		err := CheckDataDir(dir)
		var ref *RefusalError
		if !errors.As(err, &ref) || !strings.Contains(err.Error(), "未改动") {
			t.Fatalf("CheckDataDir error = %v, want refusal", err)
		}
		if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
			t.Fatalf("CheckDataDir changed zero-size+wal dir: %v", diff)
		}
	})
	t.Run("hub.db is a directory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "hub.db"), 0o700); err != nil {
			t.Fatalf("mkdir hub.db: %v", err)
		}
		err := CheckDataDir(dir)
		var ref *RefusalError
		if !errors.As(err, &ref) || !strings.Contains(err.Error(), "是目录") {
			t.Fatalf("CheckDataDir error = %v, want directory refusal", err)
		}
	})
}

func TestRefusesUnreadableDatabaseUntouched(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores mode 000")
	}
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "hub.db")
	if err := os.WriteFile(dbPath, []byte("SQLite format 3\x00"), 0o600); err != nil {
		t.Fatalf("write db: %v", err)
	}
	if err := os.Chmod(dbPath, 0o000); err != nil {
		t.Fatalf("chmod 000: %v", err)
	}
	defer func() { _ = os.Chmod(dbPath, 0o600) }()
	before := snapshotDir(t, dir)
	err := CheckDataDir(dir)
	var ref *RefusalError
	if !errors.As(err, &ref) || !strings.Contains(err.Error(), "无法读取数据库文件") || !strings.Contains(err.Error(), "未改动") {
		t.Fatalf("CheckDataDir error = %v, want unreadable refusal", err)
	}
	if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
		t.Fatalf("CheckDataDir changed unreadable dir: %v", diff)
	}
}

func TestFreshDirStarts(t *testing.T) {
	t.Run("missing dir is not created by check", func(t *testing.T) {
		parent := t.TempDir()
		dir := filepath.Join(parent, "fresh-data")
		if err := CheckDataDir(dir); err != nil {
			t.Fatalf("CheckDataDir missing dir: %v", err)
		}
		if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("CheckDataDir created dir: err=%v", err)
		}
	})
	t.Run("empty dir untouched by check", func(t *testing.T) {
		dir := t.TempDir()
		before := snapshotDir(t, dir)
		if err := CheckDataDir(dir); err != nil {
			t.Fatalf("CheckDataDir empty dir: %v", err)
		}
		if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
			t.Fatalf("CheckDataDir changed empty dir: %v", diff)
		}
	})
	t.Run("zero-size hub.db without wal is fresh", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, "hub.db")
		if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
			t.Fatalf("write empty hub.db: %v", err)
		}
		before := snapshotDir(t, dir)
		if err := CheckDataDir(dir); err != nil {
			t.Fatalf("CheckDataDir zero-size: %v", err)
		}
		if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
			t.Fatalf("CheckDataDir changed zero-size dir: %v", diff)
		}
		db, err := Open(dbPath)
		if err != nil {
			t.Fatalf("Open zero-size: %v", err)
		}
		defer func() { _ = db.Close() }()
		if v, _ := db.SchemaVersion(); v != LatestVersion {
			t.Fatalf("user_version = %d, want %d", v, LatestVersion)
		}
	})
}

func TestSymlinkedDataDir(t *testing.T) {
	t.Run("symlink to legacy dir refused untouched", func(t *testing.T) {
		target := buildLegacyDBFromSQL(t, "legacy_v12.sql")
		linkParent := t.TempDir()
		link := filepath.Join(linkParent, "data-link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		before := snapshotDir(t, target)
		err := CheckDataDir(link)
		var ref *RefusalError
		if !errors.As(err, &ref) {
			t.Fatalf("CheckDataDir error = %v, want *RefusalError", err)
		}
		for _, want := range []string{"这是旧版数据，新版不能用", link, "未改动"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("symlink refusal message %q missing %q", err.Error(), want)
			}
		}
		if diff := snapshotDiff(before, snapshotDir(t, target)); len(diff) > 0 {
			t.Fatalf("CheckDataDir changed symlink target: %v", diff)
		}
		if info, err := os.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
			t.Fatalf("symlink replaced: info=%v err=%v", info, err)
		}
	})
	t.Run("symlink to fresh dir starts", func(t *testing.T) {
		target := t.TempDir()
		linkParent := t.TempDir()
		link := filepath.Join(linkParent, "data-link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if err := CheckDataDir(link); err != nil {
			t.Fatalf("CheckDataDir fresh symlink: %v", err)
		}
		db, err := Open(filepath.Join(link, "hub.db"))
		if err != nil {
			t.Fatalf("Open via symlink: %v", err)
		}
		defer func() { _ = db.Close() }()
		if v, _ := db.SchemaVersion(); v != LatestVersion {
			t.Fatalf("user_version = %d, want %d", v, LatestVersion)
		}
	})
}

// Version 0 is a fresh database (header written before the first schema tx
// commits), not old-format data; old format is v1–99.
func TestVersionZeroIsFresh(t *testing.T) {
	t.Run("plain v0 header", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, "hub.db")
		raw, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatalf("open raw sqlite: %v", err)
		}
		raw.SetMaxOpenConns(1)
		for _, stmt := range []string{`CREATE TABLE tmp (id TEXT)`, `DROP TABLE tmp`} {
			if _, err := raw.Exec(stmt); err != nil {
				raw.Close()
				t.Fatalf("raw exec %q: %v", stmt, err)
			}
		}
		if err := raw.Close(); err != nil {
			t.Fatalf("close raw sqlite: %v", err)
		}
		if got := headerUserVersion(t, dbPath); got != 0 {
			t.Fatalf("raw fixture user_version = %d, want 0", got)
		}
		before := snapshotDir(t, dir)
		if err := CheckDataDir(dir); err != nil {
			t.Fatalf("CheckDataDir v0: %v", err)
		}
		if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
			t.Fatalf("CheckDataDir changed v0 dir: %v", diff)
		}
		db, err := Open(dbPath)
		if err != nil {
			t.Fatalf("Open v0: %v", err)
		}
		defer func() { _ = db.Close() }()
		if v, _ := db.SchemaVersion(); v != LatestVersion {
			t.Fatalf("user_version after Open v0 = %d, want %d", v, LatestVersion)
		}
	})

	t.Run("v0 with non-empty wal", func(t *testing.T) {
		staging := t.TempDir()
		stageDB := filepath.Join(staging, "hub.db")
		raw, err := sql.Open("sqlite", "file:"+stageDB+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatalf("open staging: %v", err)
		}
		raw.SetMaxOpenConns(1)
		for _, stmt := range []string{`CREATE TABLE tmp (id TEXT)`, `DROP TABLE tmp`} {
			if _, err := raw.Exec(stmt); err != nil {
				raw.Close()
				t.Fatalf("stage exec %q: %v", stmt, err)
			}
		}
		walInfo, err := os.Stat(stageDB + "-wal")
		if err != nil || walInfo.Size() == 0 {
			raw.Close()
			t.Fatalf("staging wal missing/empty: info=%v err=%v", walInfo, err)
		}
		if got := headerUserVersion(t, stageDB); got != 0 {
			raw.Close()
			t.Fatalf("staging header user_version = %d, want 0", got)
		}
		dir := t.TempDir()
		if err := copyFile(stageDB, filepath.Join(dir, "hub.db")); err != nil {
			raw.Close()
			t.Fatalf("copy db: %v", err)
		}
		if err := copyFile(stageDB+"-wal", filepath.Join(dir, "hub.db-wal")); err != nil {
			raw.Close()
			t.Fatalf("copy wal: %v", err)
		}
		raw.Close()

		before := snapshotDir(t, dir)
		if err := CheckDataDir(dir); err != nil {
			t.Fatalf("CheckDataDir v0 wal: %v", err)
		}
		if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
			t.Fatalf("CheckDataDir changed v0 wal dir: %v", diff)
		}
		db, err := Open(filepath.Join(dir, "hub.db"))
		if err != nil {
			t.Fatalf("Open v0 wal: %v", err)
		}
		defer func() { _ = db.Close() }()
		if v, _ := db.SchemaVersion(); v != LatestVersion {
			t.Fatalf("user_version after Open v0 wal = %d, want %d", v, LatestVersion)
		}
	})
}

// A truncated or corrupt file that still starts with a valid SQLite magic and
// a v100 header must be refused before the hub creates any files.
func TestRefusesTruncatedOrCorruptValidHeader(t *testing.T) {
	fullDir := t.TempDir()
	fullPath := filepath.Join(fullDir, "hub.db")
	db, err := Open(fullPath)
	if err != nil {
		t.Fatalf("Open full: %v", err)
	}
	_ = db.Close()
	full, err := os.ReadFile(fullPath)
	if err != nil {
		t.Fatalf("read full db: %v", err)
	}
	if headerUserVersion(t, fullPath) != LatestVersion {
		t.Fatalf("full db version = %d, want %d", headerUserVersion(t, fullPath), LatestVersion)
	}

	badHeader := append([]byte(nil), full...)
	badHeader[16], badHeader[17] = 0x00, 0x03 // invalid page size 3

	cases := []struct {
		name string
		data []byte
	}{
		{name: "100-byte prefix", data: full[:100]},
		{name: "bad page size", data: badHeader},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dbPath := filepath.Join(dir, "hub.db")
			if err := os.WriteFile(dbPath, tc.data, 0o600); err != nil {
				t.Fatalf("write corrupt db: %v", err)
			}
			before := snapshotDir(t, dir)
			err := CheckDataDir(dir)
			var ref *RefusalError
			if !errors.As(err, &ref) || !strings.Contains(err.Error(), "不是有效的 SQLite 数据库") || !strings.Contains(err.Error(), "未改动") {
				t.Fatalf("CheckDataDir error = %v, want invalid SQLite refusal", err)
			}
			if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
				t.Fatalf("CheckDataDir changed corrupt dir: %v", diff)
			}
			_, err = Open(dbPath)
			if !errors.As(err, &ref) || !strings.Contains(err.Error(), "不是有效的 SQLite 数据库") {
				t.Fatalf("Open error = %v, want invalid SQLite refusal", err)
			}
			if diff := snapshotDiff(before, snapshotDir(t, dir)); len(diff) > 0 {
				t.Fatalf("Open changed corrupt dir: %v", diff)
			}
		})
	}
}
