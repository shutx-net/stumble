// Package fingerprint holds the digest format shared by every kind of
// fingerprint stumble computes.
package fingerprint

import (
	"crypto/sha256"
	"encoding/hex"
)

// SchemaVersion is the version of the fingerprint schema. It is part of the
// digest prefixes, so changing a normalization rule means bumping it.
const SchemaVersion = 1

// Digest returns "sha256:" followed by the hex SHA-256 of prefix, a newline
// and data. The prefix names the kind and version of the fingerprint
// (for example "stumble-section-v1"), so equal bytes of different kinds never
// produce equal digests.
func Digest(prefix string, data []byte) string {
	h := sha256.New()
	h.Write([]byte(prefix))
	h.Write([]byte{'\n'})
	h.Write(data)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
