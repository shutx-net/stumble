// Package fp is a fixture for the fingerprint tests.
package fp

import (
	"errors"
	"io"
)

// Store keeps objects.
type Store struct {
	Root string `json:"root"`
	size int    `json:"-"`
	io.Reader
	cache map[string][]byte
}

// Alias is another name of Store.
type Alias = Store

// Reader reads things.
type Reader interface {
	Read(p []byte) (n int, err error)
	io.Closer
	flush() error
}

// Number is a type set.
type Number interface {
	~int | ~int64
}

// Pair holds two values.
type Pair[K comparable, V any] struct {
	Key K
	Val V
}

// Handler is a function type.
type Handler func(name string, args ...any) (ok bool)

// Level is a log level.
type Level int

const (
	// LevelDebug is the lowest level.
	LevelDebug Level = iota
	LevelInfo
	LevelWarn
	_
	LevelError
)

// MaxSize is the size limit in bytes.
const MaxSize = 1 << 20

// Banner is printed at startup.
const Banner = `line one
line two\n`

var (
	// Default is the default store.
	Default = &Store{Root: "/tmp"}
	// ErrNotFound reports a missing object.
	ErrNotFound = errors.New("not found")

	first, second = split()
	counter       int
)

func split() (int, int) { return 1, 2 }
