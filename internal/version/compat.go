package version

import "strings"

// Hub ↔ Node build compatibility declaration.
//
// IMPORTANT: every release that changes the Hub↔Node contract must review and
// update the two constants below. They are the single source of truth for:
//   - the `compatible` / `compatRange` projection on the nodes API,
//   - creation/start placement checks (NODE_VERSION_INCOMPATIBLE),
//   - node.welcome (HubVersion + range) and the node-side warning,
//   - picking a hub-hosted node build to update to.
//
// The range is inclusive at NodeCompatMin and exclusive at NodeCompatMax. Only
// the numeric MAJOR.MINOR.PATCH tuple participates: suffixes such as
// `-alpha.1`, `-alpha.3`, `-rc.6` or `-m14fix3` do not change compatibility, so
// v0.2.0-alpha.1 and v0.2.0-alpha.3 are both compatible with this hub.
//
// Current release line: v0.2.x (starting at v0.2.0-alpha.1). Keep both bounds
// aligned with the release line whenever the Hub↔Node contract changes.
const (
	NodeCompatMin = "0.2.0"
	NodeCompatMax = "0.3.0"
)

// CompatRangeString renders the declared range for APIs, logs and docs.
func CompatRangeString() string {
	return ">=" + NodeCompatMin + " <" + NodeCompatMax
}

// Compatible reports whether a node build label is inside the declared range.
func Compatible(nodeVersion string) bool {
	return InRange(nodeVersion, NodeCompatMin, NodeCompatMax)
}

// InRange reports whether label is inside [min, max) by numeric tuple. An
// empty bound is unbounded on that side; if both bounds are empty the range is
// undeclared and nothing matches. Unparseable labels never match.
func InRange(label, min, max string) bool {
	min, max = strings.TrimSpace(min), strings.TrimSpace(max)
	if min == "" && max == "" {
		return false
	}
	v, ok := Parse(label)
	if !ok {
		return false
	}
	if min != "" {
		lo, ok := Parse(min)
		if !ok || Compare(v, lo) < 0 {
			return false
		}
	}
	if max != "" {
		hi, ok := Parse(max)
		if !ok || Compare(v, hi) >= 0 {
			return false
		}
	}
	return true
}

// CompatibleWithHub reports whether a node build is compatible with a hub
// whose own build label is hubVersion: inside the declared node range, or the
// exact same build label as the hub. The same-build rule covers development
// builds (default 0.1.0-dev) and the hub's auto-started local node, which ships
// from the same binary and would otherwise be blocked by the release range.
func CompatibleWithHub(hubVersion, nodeVersion string) bool {
	return Compatible(nodeVersion) || SameLabel(hubVersion, nodeVersion)
}

// CompatibleBuild reports compatibility from the range a hub advertised in
// node.welcome. When no range is advertised (older hub), compatibility is
// unknown and treated as compatible so the node does not log spurious warnings.
func CompatibleBuild(hubVersion, nodeVersion, min, max string) bool {
	if strings.TrimSpace(min) == "" && strings.TrimSpace(max) == "" {
		return true
	}
	return InRange(nodeVersion, min, max) || SameLabel(hubVersion, nodeVersion)
}
