package workspace

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// operationIDPattern limits client keys to single portable filename components.
var operationIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// ValidOperationID checks the syntax used for provision identity and temporary artifact naming.
func ValidOperationID(id string) bool { return operationIDPattern.MatchString(id) }

// ValidateBranchPrefix checks a prefix for a generated Git branch name.
func ValidateBranchPrefix(prefix string) error {
	if strings.TrimSpace(prefix) == "" || strings.HasPrefix(prefix, "-") ||
		strings.Contains(prefix, "..") || strings.Contains(prefix, "@{") || strings.HasSuffix(prefix, ".") ||
		strings.ContainsAny(prefix, "~^:?*[\\") || strings.ContainsFunc(prefix, invalidRefRune) {
		return fmt.Errorf("invalid Git branch prefix %q", prefix)
	}

	// One trailing separator is allowed for prefixes that specify a ref namespace.
	for component := range strings.SplitSeq(strings.TrimSuffix(prefix, "/"), "/") {
		if component == "" || strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
			return fmt.Errorf("invalid Git branch prefix %q", prefix)
		}
	}
	return nil
}

// invalidRefRune rejects whitespace and control characters in ref names.
func invalidRefRune(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }

// IsStrictlyInside reports whether target is a proper descendant of the canonical storage root.
func IsStrictlyInside(target, storageRoot string) bool {
	if !canonicalPath(target) || !canonicalPath(storageRoot) || target == storageRoot {
		return false
	}
	// The separator boundary excludes sibling names that share the directory prefix.
	separator := string(filepath.Separator)
	return strings.HasPrefix(target, strings.TrimSuffix(storageRoot, separator)+separator)
}

// ContainsPath reports whether target is the canonical root itself or a proper descendant.
func ContainsPath(root, target string) bool {
	return (root == target && canonicalPath(root)) || IsStrictlyInside(target, root)
}

// DisjointDirectories reports whether neither canonical directory contains the other.
func DisjointDirectories(a, b string) bool {
	return canonicalPath(a) && canonicalPath(b) && a != b &&
		!IsStrictlyInside(a, b) && !IsStrictlyInside(b, a)
}

// canonicalPath checks the lexical precondition without accessing the filesystem.
func canonicalPath(path string) bool { return filepath.IsAbs(path) && filepath.Clean(path) == path }

// CanDeleteBranch reports whether an observed branch is eligible for optional deletion.
func CanDeleteBranch(branch, defaultBranch string, merged, occupiedElsewhere bool) bool {
	return branch != "" && branch != defaultBranch && merged && !occupiedElsewhere
}
