//go:build integration

package harness

import (
	"crypto/sha256"
	"encoding/hex"
)

// ImageDigest describes an image as received on the native wire.
type ImageDigest struct {
	// MediaType is the declared image media type.
	MediaType string `json:"media_type"`
	// SHA256Digest identifies the decoded bytes.
	SHA256Digest string `json:"sha256_digest"`
}

// DigestImage pairs the received media type with a digest of the decoded bytes.
func DigestImage(mediaType string, data []byte) ImageDigest {
	sum := sha256.Sum256(data)
	return ImageDigest{
		MediaType:    mediaType,
		SHA256Digest: hex.EncodeToString(sum[:]),
	}
}
