Intro text before any heading,
wrapped over two lines.

# Content Addressable Storage

The store keeps objects by content.
It never overwrites them.

## Hash Algorithm

SHA-256 is used for content
addressing, wrapped softly
across three lines.

```go
func Hash(b []byte) [32]byte {

	return sha256.Sum256(b)
}
```

### Collision handling

Collisions are treated as fatal.

## Deduplication

`PutObject()` prevents duplicate objects.

# ハッシュ方式

日本語の本文です。
改行を含みます。

## 正規化

> quoted text
> continues here

- item one
  continues
- item two
