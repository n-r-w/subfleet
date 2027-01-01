// Package filerevision identifies exact file contents across reads and writes.
package filerevision

import (
	"crypto/sha256"
	"encoding/hex"
)

// Hash returns the lowercase SHA-256 digest of the original bytes before text normalization.
func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
