package chunk

import (
	"errors"
	"iter"
)

// ErrInvalidSize is returned when a chunk size is less than or equal to zero.
var ErrInvalidSize = errors.New("chunk: size must be greater than zero")

// Chunk splits s into contiguous sub-slices of length size. The final chunk
// may be shorter when len(s) is not evenly divisible by size. It returns
// ErrInvalidSize when size <= 0 and nil, nil when s is empty.
func Chunk[S ~[]E, E any](s S, size int) ([]S, error) {
	if size <= 0 {
		return nil, ErrInvalidSize
	}
	if len(s) == 0 {
		return nil, nil
	}
	count := (len(s) + size - 1) / size
	out := make([]S, 0, count)
	for i := 0; i < len(s); i += size {
		end := min(i+size, len(s))
		out = append(out, s[i:end])
	}
	return out, nil
}

// ChunkSeq returns a lazy iterator that yields contiguous sub-slices of s of
// length size. The final chunk may be shorter when len(s) is not evenly
// divisible by size. It returns ErrInvalidSize when size <= 0.
func ChunkSeq[S ~[]E, E any](s S, size int) (iter.Seq[S], error) {
	if size <= 0 {
		return nil, ErrInvalidSize
	}
	return func(yield func(S) bool) {
		for i := 0; i < len(s); i += size {
			end := min(i+size, len(s))
			if !yield(s[i:end]) {
				return
			}
		}
	}, nil
}
