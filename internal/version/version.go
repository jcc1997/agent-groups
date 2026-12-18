// Package version implements the semver-lite parsing/comparison used for
// Agent Groups build labels and the Hub↔Node compatibility check.
//
// Build labels are set at link time (`-ldflags "-X main.version=..."`) and
// look like v1.0.1-m14fix3, v1.0.1-m14fix2, v1.0.0-rc.6,
// v1.0.0-4-gde59d76-mcpfix or 0.1.0-dev. Only the leading v?MAJOR.MINOR.PATCH
// tuple participates in compatibility; suffixes are kept for build ordering.
package version

import (
	"fmt"
	"strings"
)

// Version is a parsed semver-lite build label.
type Version struct {
	Major  int
	Minor  int
	Patch  int
	Suffix string // raw suffix after PATCH, including its leading "-" etc.
}

// String renders the parsed version (numeric tuple plus original suffix).
func (v Version) String() string {
	return fmt.Sprintf("%d.%d.%d%s", v.Major, v.Minor, v.Patch, v.Suffix)
}

// Parse parses the leading optional v/V + MAJOR.MINOR.PATCH of label. Anything
// after PATCH is preserved as Suffix as long as it does not start with a digit
// or another dot (so "1.2.3.4" and "1.2" are rejected, while "1.0.1-m14fix3",
// "1.0.0-4-gde59d76-mcpfix" and "1.0.0-rc.6" are accepted).
func Parse(label string) (Version, bool) {
	s := strings.TrimSpace(label)
	if s == "" {
		return Version{}, false
	}
	i := 0
	if s[0] == 'v' || s[0] == 'V' {
		i++
	}
	const maxInt32 = int(^uint32(0) >> 1)
	readNum := func() (int, bool) {
		start := i
		n := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			digit := int(s[i] - '0')
			if n > (maxInt32-digit)/10 {
				return 0, false
			}
			n = n*10 + digit
			i++
		}
		return n, i > start
	}
	major, ok := readNum()
	if !ok || i >= len(s) || s[i] != '.' {
		return Version{}, false
	}
	i++
	minor, ok := readNum()
	if !ok || i >= len(s) || s[i] != '.' {
		return Version{}, false
	}
	i++
	patch, ok := readNum()
	if !ok {
		return Version{}, false
	}
	suffix := s[i:]
	if suffix != "" {
		c := suffix[0]
		if c == '.' || (c >= '0' && c <= '9') {
			return Version{}, false
		}
	}
	return Version{Major: major, Minor: minor, Patch: patch, Suffix: suffix}, true
}

// Compare compares only the numeric MAJOR.MINOR.PATCH tuples of a and b.
func Compare(a, b Version) int {
	switch {
	case a.Major != b.Major:
		if a.Major < b.Major {
			return -1
		}
		return 1
	case a.Minor != b.Minor:
		if a.Minor < b.Minor {
			return -1
		}
		return 1
	case a.Patch != b.Patch:
		if a.Patch < b.Patch {
			return -1
		}
		return 1
	default:
		return 0
	}
}

// CompareLabels orders two full build labels: numeric tuple first, then the
// suffix. It returns 0 only when the labels denote the same build (ignoring a
// leading v/V). Hotfix-style suffixes after a release (v1.0.1-m14fix2 →
// v1.0.1-m14fix3) sort after the plain release and are ordered naturally
// (m14fix9 < m14fix10); prerelease-style suffixes (-rc.1, -alpha, -beta, -dev)
// sort before it.
func CompareLabels(a, b string) int {
	va, oka := Parse(a)
	vb, okb := Parse(b)
	switch {
	case !oka && !okb:
		return strings.Compare(normalizeLabel(a), normalizeLabel(b))
	case !oka:
		return -1
	case !okb:
		return 1
	}
	if c := Compare(va, vb); c != 0 {
		return c
	}
	return compareSuffix(va.Suffix, vb.Suffix)
}

// Newer reports whether candidate is a strictly newer build label than current.
// A candidate must be a well-formed label; an unparseable/empty current build
// (legacy or dev node) is treated as older than any well-formed candidate.
func Newer(candidate, current string) bool {
	if _, ok := Parse(candidate); !ok {
		return false
	}
	if _, ok := Parse(current); !ok {
		return true
	}
	return CompareLabels(candidate, current) > 0
}

// SameLabel reports whether two labels name the same build after trimming and
// removing an optional leading v/V. Empty labels are never the same build.
func SameLabel(a, b string) bool {
	na, nb := normalizeLabel(a), normalizeLabel(b)
	return na != "" && na == nb
}

func normalizeLabel(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 1 && (s[0] == 'v' || s[0] == 'V') && s[1] >= '0' && s[1] <= '9' {
		s = s[1:]
	}
	return s
}

func compareSuffix(a, b string) int {
	if a == b {
		return 0
	}
	aPre, bPre := isPrereleaseSuffix(a), isPrereleaseSuffix(b)
	switch {
	case a == "":
		if bPre {
			return 1 // plain release is newer than its prerelease
		}
		return -1 // hotfix-style suffix is newer than the plain release
	case b == "":
		if aPre {
			return -1
		}
		return 1
	case aPre != bPre:
		if aPre {
			return -1
		}
		return 1
	}
	return compareNatural(a, b)
}

func isPrereleaseSuffix(s string) bool {
	t := strings.ToLower(strings.TrimLeft(s, "-+._"))
	for _, p := range []string{"rc", "alpha", "beta", "pre", "dev", "snapshot", "canary"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

// compareNatural compares two strings treating digit runs as numbers, so
// "-m14fix9" < "-m14fix10" and "sess-2" < "sess-10".
func compareNatural(a, b string) int {
	i, j := 0, 0
	for {
		if i == len(a) || j == len(b) {
			switch {
			case i == len(a) && j == len(b):
				return 0
			case i == len(a):
				return -1
			default:
				return 1
			}
		}
		ca, cb := a[i], b[j]
		da, db := ca >= '0' && ca <= '9', cb >= '0' && cb <= '9'
		if da && db {
			ia, jb := i, j
			for ia < len(a) && a[ia] >= '0' && a[ia] <= '9' {
				ia++
			}
			for jb < len(b) && b[jb] >= '0' && b[jb] <= '9' {
				jb++
			}
			sa := strings.TrimLeft(a[i:ia], "0")
			sb := strings.TrimLeft(b[j:jb], "0")
			if sa == "" {
				sa = "0"
			}
			if sb == "" {
				sb = "0"
			}
			if len(sa) != len(sb) {
				if len(sa) < len(sb) {
					return -1
				}
				return 1
			}
			if sa != sb {
				if sa < sb {
					return -1
				}
				return 1
			}
			i, j = ia, jb
			continue
		}
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
		i++
		j++
	}
}
