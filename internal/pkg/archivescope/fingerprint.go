// Package archivescope computes deterministic digests over archived root sets.
package archivescope

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
)

// Fingerprint computes a deterministic SHA-256 hex digest over sorted root IDs.
func Fingerprint(ids []string) string {
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	hasher := sha256.New()
	for _, id := range sorted {
		_, _ = hasher.Write([]byte(strconv.Itoa(len(id))))
		_, _ = hasher.Write([]byte{':'})
		_, _ = hasher.Write([]byte(id))
		_, _ = hasher.Write([]byte{'\n'})
	}
	return hex.EncodeToString(hasher.Sum(nil))
}
