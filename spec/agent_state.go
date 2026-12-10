package spec

import (
	"path"
	"strings"
)

// AgentState kind values.
const (
	AgentStateDir  = "dir"
	AgentStateFile = "file"
)

// SameAgentStateRequest compares expanded, validated agent-state
// configurations. Equivalence ignores path spelling differences and
// leading zeros in octal modes, while keeping an unspecified mode
// distinct from an explicit one.
func SameAgentStateRequest(a, b AgentState) bool {
	if path.Clean(a.Path) != path.Clean(b.Path) || a.Kind != b.Kind {
		return false
	}
	return sameOctalMode(a.Mode, b.Mode)
}

func sameOctalMode(a, b string) bool {
	return strings.TrimLeft(a, "0") == strings.TrimLeft(b, "0") && (a == "") == (b == "")
}

// isPathAncestor reports whether cleaned absolute path parent is a strict
// component-wise ancestor of cleaned absolute path child.
func isPathAncestor(parent, child string) bool {
	if parent == "" || child == "" || parent == child {
		return false
	}
	if parent == "/" {
		return strings.HasPrefix(child, "/")
	}
	return strings.HasPrefix(child, parent+"/")
}

// pathsNest reports whether two cleaned absolute paths have a strict
// component-wise ancestor/descendant relationship in either direction.
func pathsNest(a, b string) bool {
	return isPathAncestor(a, b) || isPathAncestor(b, a)
}

// pathsOverlap reports whether two cleaned absolute paths are equal or
// have a component-wise ancestor/descendant relationship.
func pathsOverlap(a, b string) bool {
	return a == b || pathsNest(a, b)
}
