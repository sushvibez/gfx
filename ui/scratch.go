package ui

// scratch lends out slices that live as long as one call: a layout takes
// what it needs, lays out its children, which take theirs after it, and
// gives it back. Every container of a page shares one block of memory
// instead of allocating its own.
type scratch[T any] struct {
	buf []T
	n   int // how much of buf is lent
}

// take lends an empty slice with room for n. The room is all there is: an
// append past it must not run into what the next call is lent.
func (s *scratch[T]) take(n int) []T {
	if s.n+n > len(s.buf) {
		// A slice already lent keeps the old block.
		s.buf = make([]T, max(2*len(s.buf), s.n+n, 64))
	}
	at := s.n
	s.n += n
	return s.buf[at:at:s.n]
}

// give takes back the last slice lent, as take returned it.
func (s *scratch[T]) give(lent []T) {
	clear(lent[:cap(lent)]) // hold no elements
	s.n -= cap(lent)
}
