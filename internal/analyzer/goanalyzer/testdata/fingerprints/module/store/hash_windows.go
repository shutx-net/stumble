//go:build windows && !arm

package store

// ComputeHash hashes data.
func ComputeHash(data []byte) string {
	return "windows"
}

// Block is the block size.
const Block = 512
