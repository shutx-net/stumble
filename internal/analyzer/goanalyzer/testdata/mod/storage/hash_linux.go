//go:build linux

package storage

// ComputeHash hashes data.
func ComputeHash(data []byte) string {
	return "linux"
}
