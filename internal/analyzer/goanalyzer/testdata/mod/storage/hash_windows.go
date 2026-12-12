//go:build windows

package storage

// ComputeHash hashes data.
func ComputeHash(data []byte) string {
	return "windows"
}
