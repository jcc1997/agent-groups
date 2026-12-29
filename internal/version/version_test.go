package version

import "testing"

func TestParse(t *testing.T) {
	cases := []struct {
		label  string
		major  int
		minor  int
		patch  int
		suffix string
		ok     bool
	}{
		{"v1.0.1", 1, 0, 1, "", true},
		{"v1.0.1-m14fix3", 1, 0, 1, "-m14fix3", true},
		{"v1.0.1-m14fix2", 1, 0, 1, "-m14fix2", true},
		{"1.0.0-4-gde59d76-mcpfix", 1, 0, 0, "-4-gde59d76-mcpfix", true},
		{"v1.0.0-rc.6", 1, 0, 0, "-rc.6", true},
		{"0.1.0-dev", 0, 1, 0, "-dev", true},
		{"V1.2.3", 1, 2, 3, "", true},
		{"  1.0.1+build.5  ", 1, 0, 1, "+build.5", true},
		{"", 0, 0, 0, "", false},
		{"test", 0, 0, 0, "", false},
		{"1", 0, 0, 0, "", false},
		{"1.2", 0, 0, 0, "", false},
		{"1.2.", 0, 0, 0, "", false},
		{"1.2.3.4", 0, 0, 0, "", false},
		{"v1.2.3-rc.1", 1, 2, 3, "-rc.1", true},
		{"version", 0, 0, 0, "", false},
	}
	for _, tc := range cases {
		got, ok := Parse(tc.label)
		if ok != tc.ok {
			t.Errorf("Parse(%q) ok = %v, want %v", tc.label, ok, tc.ok)
			continue
		}
		if !ok {
			continue
		}
		if got.Major != tc.major || got.Minor != tc.minor || got.Patch != tc.patch || got.Suffix != tc.suffix {
			t.Errorf("Parse(%q) = %+v, want %d.%d.%d%s", tc.label, got, tc.major, tc.minor, tc.patch, tc.suffix)
		}
	}
}

func TestCompareNumericTupleOnly(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.0.1-m14fix2", "v1.0.1-m14fix3", 0},
		{"v1.0.0", "v1.0.1-m14fix2", -1},
		{"v1.1.0", "v1.0.9", 1},
		{"1.0.1", "v1.0.1", 0},
		{"1.0.10", "1.0.9", 1},
	}
	for _, tc := range cases {
		a, ok := Parse(tc.a)
		if !ok {
			t.Fatalf("Parse(%q) failed", tc.a)
		}
		b, ok := Parse(tc.b)
		if !ok {
			t.Fatalf("Parse(%q) failed", tc.b)
		}
		if got := Compare(a, b); got != tc.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCompareLabelsOrdersBuilds(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.0.1-m14fix3", "v1.0.1-m14fix2", 1},
		{"v1.0.1-m14fix2", "v1.0.1-m14fix3", -1},
		{"v1.0.1-m14fix10", "v1.0.1-m14fix9", 1},
		{"v1.0.1", "v1.0.1-m14fix2", -1},
		{"v1.0.1-m14fix2", "v1.0.1", 1},
		{"v1.0.1-rc.1", "v1.0.1", -1},
		{"v1.0.1-rc.1", "v1.0.1-m14fix2", -1},
		{"v1.1.0", "v1.0.9", 1},
		{"v1.0.0", "v1.0.1-m14fix2", -1},
		{"1.0.1", "v1.0.1", 0},
		{"v1.0.1-m14fix2", "1.0.1-m14fix2", 0},
	}
	for _, tc := range cases {
		if got := CompareLabels(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareLabels(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestNewer(t *testing.T) {
	cases := []struct {
		candidate, current string
		want               bool
	}{
		{"v1.0.1-m14fix3", "v1.0.1-m14fix2", true},
		{"v1.0.1-m14fix2", "v1.0.1-m14fix3", false},
		{"v1.0.1-m14fix3", "v1.0.1-m14fix3", false},
		{"v1.0.1-m14fix3", "v1.0.1-m14fix2", true},
		{"1.0.1", "v1.0.1", false},
		{"v1.0.1", "v1.0.0", true},
		{"v1.0.0", "v1.0.1-m14fix2", false},
		{"v1.1.0", "v1.0.9", true},
		{"v1.0.1", "", true},
		{"v1.0.1", "test", true},
		{"test", "v1.0.1", false},
		{"", "", false},
	}
	for _, tc := range cases {
		if got := Newer(tc.candidate, tc.current); got != tc.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", tc.candidate, tc.current, got, tc.want)
		}
	}
}

func TestCompatibleDeclaredRange(t *testing.T) {
	if NodeCompatMin != "0.2.0" || NodeCompatMax != "0.3.0" {
		t.Fatalf("declared range changed without updating tests: %s", CompatRangeString())
	}
	if got := CompatRangeString(); got != ">=0.2.0 <0.3.0" {
		t.Fatalf("CompatRangeString() = %q", got)
	}
	cases := []struct {
		label string
		want  bool
	}{
		{"0.2.0", true}, // inclusive min
		{"v0.2.0-alpha.1", true},
		{"v0.2.0-alpha.2", true},
		{"v0.2.0-alpha.3", true},
		{"0.2.1", true},
		{"0.3.0", false}, // exclusive max
		{"v0.3.0-rc.1", false},
		{"v0.1.0", false},
		{"v0.1.0-rc.6", false},
		{"v1.0.1", false}, // pre-restart release line is no longer accepted
		{"v1.1.0", false},
		{"2.0.0", false},
		{"0.1.0-dev", false},
		{"test", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := Compatible(tc.label); got != tc.want {
			t.Errorf("Compatible(%q) = %v, want %v", tc.label, got, tc.want)
		}
	}
}

func TestInRangeBounds(t *testing.T) {
	cases := []struct {
		label, min, max string
		want            bool
	}{
		{"1.0.5", "1.0.0", "1.1.0", true},
		{"1.0.0", "1.0.0", "1.1.0", true},
		{"1.1.0", "1.0.0", "1.1.0", false},
		{"0.9.0", "", "1.0.0", true},
		{"9.0.0", "1.0.0", "", true},
		{"1.0.0", "", "", false},
		{"1.0.5", "bad", "1.1.0", false},
		{"1.0.5", "1.0.0", "bad", false},
		{"bad", "1.0.0", "1.1.0", false},
	}
	for _, tc := range cases {
		if got := InRange(tc.label, tc.min, tc.max); got != tc.want {
			t.Errorf("InRange(%q, %q, %q) = %v, want %v", tc.label, tc.min, tc.max, got, tc.want)
		}
	}
}

func TestCompatibleWithHubSameBuildRule(t *testing.T) {
	cases := []struct {
		hub, node string
		want      bool
	}{
		{"v0.2.0-alpha.3", "v0.2.0-alpha.1", true}, // same release line
		{"v0.2.0-alpha.3", "v0.2.0-alpha.3", true},
		{"v0.2.0-alpha.3", "v0.1.0", false},
		{"v0.2.0-alpha.3", "test", false},
		{"v0.1.0", "v0.2.0-alpha.2", true}, // range is independent of hub label
		{"0.1.0-dev", "0.1.0-dev", true},   // dev build: same binary
		{"0.1.0-dev", "0.2.0", true},       // range still accepts a real node build
		{"0.1.0-dev", "v0.1.0", false},
		{"test", "test", true},
		{"test", "v0.1.0", false},
		{"v0.2.0-alpha.3", "0.2.0-alpha.3", true}, // v prefix ignored for same-build
	}
	for _, tc := range cases {
		if got := CompatibleWithHub(tc.hub, tc.node); got != tc.want {
			t.Errorf("CompatibleWithHub(%q, %q) = %v, want %v", tc.hub, tc.node, got, tc.want)
		}
	}
}

func TestCompatibleBuildFromWelcomeRange(t *testing.T) {
	cases := []struct {
		hub, node, min, max string
		want                bool
	}{
		// Older hub without range fields: unknown, never warn.
		{"", "v0.1.0", "", "", true},
		{"v0.2.0-alpha.3", "v0.1.0", "", "", true},
		{"v0.2.0-alpha.3", "v0.2.0-alpha.2", NodeCompatMin, NodeCompatMax, true},
		{"v0.2.0-alpha.3", "v0.2.0-alpha.1", NodeCompatMin, NodeCompatMax, true},
		{"v0.2.0-alpha.3", "v0.1.0", NodeCompatMin, NodeCompatMax, false},
		{"0.1.0-dev", "0.1.0-dev", NodeCompatMin, NodeCompatMax, true},
		{"v0.2.0-alpha.3", "v0.3.0", NodeCompatMin, NodeCompatMax, false},
	}
	for _, tc := range cases {
		if got := CompatibleBuild(tc.hub, tc.node, tc.min, tc.max); got != tc.want {
			t.Errorf("CompatibleBuild(%q, %q, %q, %q) = %v, want %v", tc.hub, tc.node, tc.min, tc.max, got, tc.want)
		}
	}
}
