// Package storage is a fixture.
package storage

import "io"

// Store keeps objects.
type Store struct {
	Root string
	size int
	io.Reader
}

// Reader reads things.
type Reader interface {
	Read() error
	io.Closer
}

// Alias is an alias.
type Alias = Store

// MaxSize is the limit.
const MaxSize = 1024

var (
	// Default is the default store.
	Default = &Store{}
	_       = 1
)

func init() {}

// Put stores an object.
func (s *Store) Put() {
	_ = s
}

// Get reads an object.
func (s Store) Get() int { return 0 }

func (_ Store) Blank() {}

// Open opens a store.
func Open[T any](v T) *Store { return &Store{} }

func _() {}
