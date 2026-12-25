package sqlite

import (
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// RefusalError reports data this binary cannot open. Nothing on disk was
// changed. Its message is plain Chinese for the user.
type RefusalError struct {
	msg string
}

func (e *RefusalError) Error() string { return e.msg }

func refusal(format string, args ...any) error {
	return &RefusalError{msg: fmt.Sprintf(format, args...)}
}

// CheckDataDir checks <dataDir>/hub.db without creating or modifying anything
// in dataDir. A missing database or a zero-size file without a WAL is a fresh
// directory (nil). Old-format (v1–99), newer, invalid or unreadable data is
// refused with a *RefusalError.
func CheckDataDir(dataDir string) error {
	return checkDatabaseFile(filepath.Join(dataDir, "hub.db"), dataDir, LatestVersion)
}

// checkDatabaseFile reads the SQLite header directly so an old database is
// never opened by the SQLite driver. display is the path shown to the user.
func checkDatabaseFile(path, display string, supported int) error {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if _, lerr := os.Lstat(path); lerr == nil {
				return refusal("数据库文件 %s 是无效的符号链接（未改动其中任何文件）", path)
			}
			return nil
		}
		return refusal("无法读取数据库文件 %s：%v（未改动其中任何文件）", path, err)
	}
	if info.IsDir() {
		return refusal("数据库路径 %s 是目录，不是数据库文件（未改动其中任何文件）", path)
	}
	if !info.Mode().IsRegular() {
		return refusal("数据库路径 %s 不是普通文件（未改动其中任何文件）", path)
	}
	walPath := path + "-wal"
	walInfo, walErr := os.Stat(walPath)
	if walErr != nil && !errors.Is(walErr, fs.ErrNotExist) {
		return refusal("无法读取数据库文件 %s：%v（未改动其中任何文件）", walPath, walErr)
	}
	walPresent := walErr == nil && walInfo.Mode().IsRegular() && walInfo.Size() > 0

	if info.Size() == 0 {
		if !walPresent {
			return nil // fresh database
		}
		return refusal("数据库文件 %s 是空文件但存在非空预写日志 %s，无法识别；请先备份，再用 --data-dir 指定一个新目录（未改动其中任何文件）", path, walPath)
	}

	header, err := readHeader(path)
	if err != nil {
		return refusal("无法读取数据库文件 %s：%v（未改动其中任何文件）", path, err)
	}
	if header == nil || !validHeaderSize(header, info.Size()) {
		return refusal("数据库文件 %s 不是有效的 SQLite 数据库（未改动其中任何文件）", path)
	}
	version := int(binary.BigEndian.Uint32(header[60:64]))
	if version == 0 && walPresent {
		version, err = versionFromWalCopy(path, walPath)
		if err != nil {
			return refusal("无法读取数据库文件 %s 的预写日志：%v（未改动其中任何文件）", path, err)
		}
	}
	return checkVersion(version, display, supported)
}

// validHeaderSize checks the header page size (bytes 16–17, value 1 means
// 65536) is a power of two in 512..65536 and the file is a whole number of
// pages, so a truncated or corrupt file is refused before Open can touch it.
func validHeaderSize(header []byte, size int64) bool {
	raw := int(binary.BigEndian.Uint16(header[16:18]))
	pageSize := raw
	if raw == 1 {
		pageSize = 65536
	}
	if pageSize < 512 || pageSize > 65536 || pageSize&(pageSize-1) != 0 {
		return false
	}
	return size >= int64(pageSize) && size%int64(pageSize) == 0
}

func checkVersion(version int, display string, supported int) error {
	// Version 0 is a fresh database (e.g. killed before the first schema tx
	// commits), not old-format data. Old format is v1–99.
	if version == 0 {
		return nil
	}
	if version < BaseVersion {
		return refusal("这是旧版数据，新版不能用；请先备份，再用 --data-dir 指定一个新目录：%s（未改动其中任何文件）", display)
	}
	if version > supported {
		return refusal("数据版本 v%d 比当前程序支持的 v%d 新；请先备份并升级程序，或用 --data-dir 指定一个新目录：%s（未改动其中任何文件）", version, supported, display)
	}
	return nil
}

// readHeader returns the first 100 bytes of a SQLite database, or nil when the
// file is too short or lacks the SQLite magic.
func readHeader(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, 100)
	if _, err := io.ReadFull(f, buf); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, nil
		}
		return nil, err
	}
	if string(buf[:16]) != "SQLite format 3\x00" {
		return nil, nil
	}
	return buf, nil
}

// versionFromWalCopy reads user_version from a copy of the database plus its
// WAL in a temp directory, leaving the original files untouched.
func versionFromWalCopy(dbPath, walPath string) (int, error) {
	tmp, err := os.MkdirTemp("", "ag-db-version-")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	dstDB := filepath.Join(tmp, "hub.db")
	dstWAL := filepath.Join(tmp, "hub.db-wal")
	if err := copyFile(dbPath, dstDB); err != nil {
		return 0, err
	}
	if err := copyFile(walPath, dstWAL); err != nil {
		return 0, err
	}
	raw, err := sql.Open("sqlite", "file:"+dstDB+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return 0, err
	}
	defer func() { _ = raw.Close() }()
	var v int
	if err := raw.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return 0, err
	}
	return v, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
