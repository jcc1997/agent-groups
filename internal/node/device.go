package node

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"unicode"
)

var (
	deviceNameOnce sync.Once
	deviceName     string
)

// DeviceName returns the human-readable name of this machine.
//
// macOS: ComputerName (System Settings → General → Sharing), then LocalHostName,
// then hostname. Linux: hostname. Windows: COMPUTERNAME. AG_NODE_NAME overrides.
func DeviceName() string {
	deviceNameOnce.Do(func() {
		deviceName = normalizeDeviceName(resolveDeviceName())
	})
	return deviceName
}

func resolveDeviceName() string {
	if v := strings.TrimSpace(os.Getenv("AG_NODE_NAME")); v != "" {
		return v
	}
	if runtime.GOOS == "darwin" {
		for _, key := range []string{"ComputerName", "LocalHostName"} {
			if v := scutilValue(key); v != "" {
				return v
			}
		}
	}
	if runtime.GOOS == "windows" {
		if v := strings.TrimSpace(os.Getenv("COMPUTERNAME")); v != "" {
			return v
		}
	}
	if host, err := os.Hostname(); err == nil && strings.TrimSpace(host) != "" {
		return host
	}
	return "local-device"
}

func scutilValue(key string) string {
	out, err := exec.Command("scutil", "--get", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func normalizeDeviceName(raw string) string {
	raw = strings.TrimSpace(raw)
	var b strings.Builder
	lastSpace := false
	for _, r := range raw {
		if unicode.IsSpace(r) {
			if lastSpace {
				continue
			}
			b.WriteRune(' ')
			lastSpace = true
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	name := strings.TrimSpace(b.String())
	if name == "" {
		return "local-device"
	}
	runes := []rune(name)
	if len(runes) > 120 {
		name = string(runes[:120])
	}
	return name
}

// NormalizeDeviceName is exposed for tests / callers that pass a user value.
func NormalizeDeviceName(raw string) string { return normalizeDeviceName(raw) }
