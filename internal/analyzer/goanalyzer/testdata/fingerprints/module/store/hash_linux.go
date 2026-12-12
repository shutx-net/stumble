//go:build linux

package store

// ComputeHash hashes data.
func ComputeHash(data []byte) string {
	return "linux"
}

// Block is the block size.
const Block = 4096
