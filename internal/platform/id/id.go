// Package id generates opaque identifiers with a type prefix.
package id

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// New returns "<prefix>_<utc timestamp>_<random>" (D4: id = 前缀 + 时间 + 随机).
func New(prefix string) string {
	buf := make([]byte, 4)
	_, _ = rand.Read(buf)
	return prefix + "_" + time.Now().UTC().Format("20060102T150405") + "_" + hex.EncodeToString(buf)
}
