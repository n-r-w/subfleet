package memory

import (
	"encoding/base64"
	"strconv"
	"strings"
)

// Reference and identifier prefixes distinguish managed and delegated conversations.
const (
	referencePrefix   = "mref_"
	managedRef        = "c:"
	delegatedRef      = "s:"
	managedIDPrefix   = "orch-"
	delegatedIDPrefix = "sf-"
)

// EncodeRef produces a typed conversation locator, never an authorization grant.
func EncodeRef(key string, delegated bool) string {
	kind := managedRef
	if delegated {
		kind = delegatedRef
	}
	return referencePrefix + base64.RawURLEncoding.EncodeToString([]byte(kind+key))
}

// DecodeRef validates the reference kind and canonical identifier.
func DecodeRef(ref string) (key string, delegated, ok bool) {
	encoded, ok := strings.CutPrefix(ref, referencePrefix)
	if !ok || strings.ContainsAny(encoded, "\r\n") {
		return "", false, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return "", false, false
	}
	switch value := string(raw); {
	case strings.HasPrefix(value, managedRef):
		key = strings.TrimPrefix(value, managedRef)
		return key, false, canonicalID(key, managedIDPrefix)
	case strings.HasPrefix(value, delegatedRef):
		key = strings.TrimPrefix(value, delegatedRef)
		return key, true, CanonicalDelegatedID(key)
	default:
		return "", false, false
	}
}

// CanonicalDelegatedID reports whether value is a positive, canonical subagent ID.
func CanonicalDelegatedID(value string) bool {
	return canonicalID(value, delegatedIDPrefix)
}

// canonicalID accepts positive decimal sequence IDs, not user-supplied protocol tokens.
func canonicalID(value, prefix string) bool {
	digits, ok := strings.CutPrefix(value, prefix)
	if !ok || digits == "" || digits[0] == '0' {
		return false
	}
	n, err := strconv.ParseUint(digits, 10, 64)
	return err == nil && n > 0
}
