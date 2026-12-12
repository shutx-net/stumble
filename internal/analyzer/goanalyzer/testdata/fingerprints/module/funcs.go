package fp

import "sync"

// Open opens a store.
func Open[T any](v T) *Store {
	_ = v
	return &Store{Root: "."}
}

// Put stores an object.
func (s *Store) Put(key string, data []byte) error {
	if s.cache == nil {
		s.cache = map[string][]byte{}
	}
	s.cache[key] = append([]byte(nil), data...)
	return nil
}

// Get reads an object.
func (s Store) Get(key string) ([]byte, bool) {
	data, ok := s.cache[key]
	return data, ok
}

// Swap exchanges the values.
func (p *Pair[K, V]) Swap() (V, K) { return p.Val, p.Key }

// Sum adds the numbers.
//
//go:noinline
func Sum[T Number](values ...T) T {
	var total T
	for _, v := range values {
		total += v
	}
	return total
}

// Fast is implemented elsewhere.
//
//go:linkname Fast runtime.fastrand
func Fast() uint32

// Callback is called from C.
//
//export Callback
func Callback(code int) {}

// Run shows the statement forms.
func Run(ch chan int, done <-chan struct{}) (err error) {
	var mu sync.Mutex
	defer mu.Unlock()
	mu.Lock()
	apply := func(n int) int { return n * 2 }
	for i := 0; i < 3; i++ {
		select {
		case v := <-ch:
			_ = apply(v)
		case <-done:
			return nil
		default:
		}
	}
	switch x := any(err).(type) {
	case nil:
	case error:
		_ = x
	}
	return
}
