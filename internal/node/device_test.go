package node

import (
	"strings"
	"testing"
)

func TestNormalizeDeviceName(t *testing.T) {
	cases := map[string]string{
		"":                             "local-device",
		"  Jinchao's MacBook Pro  ":    "Jinchao's MacBook Pro",
		"Jinchao's\u00a0 MacBook\tPro": "Jinchao's MacBook Pro",
		"bad\x00name\x1b":              "badname",
		"host\nname":                   "host name",
	}
	for in, want := range cases {
		if got := NormalizeDeviceName(in); got != want {
			t.Fatalf("NormalizeDeviceName(%q) = %q, want %q", in, got, want)
		}
	}
	long := NormalizeDeviceName(strings.Repeat("a", 200))
	if len([]rune(long)) != 120 {
		t.Fatalf("long name runes = %d, want 120", len([]rune(long)))
	}
}
