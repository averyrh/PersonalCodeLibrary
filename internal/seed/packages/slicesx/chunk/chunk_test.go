package chunk

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
)

type customInts []int

func TestChunkInvalidSize(t *testing.T) {
	for _, size := range []int{0, -1, -10} {
		if _, err := Chunk([]int{1, 2, 3}, size); !errors.Is(err, ErrInvalidSize) {
			t.Fatalf("Chunk size %d: got err %v, want ErrInvalidSize", size, err)
		}
		if _, err := ChunkSeq([]int{1, 2, 3}, size); !errors.Is(err, ErrInvalidSize) {
			t.Fatalf("ChunkSeq size %d: got err %v, want ErrInvalidSize", size, err)
		}
	}
}

func TestChunkCases(t *testing.T) {
	tests := []struct {
		name string
		in   []int
		size int
		want [][]int
	}{
		{name: "nil slice", in: nil, size: 2, want: nil},
		{name: "empty slice", in: []int{}, size: 2, want: nil},
		{name: "size one", in: []int{1, 2, 3}, size: 1, want: [][]int{{1}, {2}, {3}}},
		{name: "exact multiple", in: []int{1, 2, 3, 4}, size: 2, want: [][]int{{1, 2}, {3, 4}}},
		{name: "with remainder", in: []int{1, 2, 3, 4, 5}, size: 2, want: [][]int{{1, 2}, {3, 4}, {5}}},
		{name: "size larger than len", in: []int{1, 2}, size: 10, want: [][]int{{1, 2}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Chunk(tc.in, tc.size)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Chunk = %v, want %v", got, tc.want)
			}

			seq, err := ChunkSeq(tc.in, tc.size)
			if err != nil {
				t.Fatalf("ChunkSeq unexpected error: %v", err)
			}
			var gotSeq [][]int
			for c := range seq {
				gotSeq = append(gotSeq, c)
			}
			if !reflect.DeepEqual(gotSeq, tc.want) {
				t.Fatalf("ChunkSeq = %v, want %v", gotSeq, tc.want)
			}
		})
	}
}

func TestChunkCustomSliceType(t *testing.T) {
	in := customInts{10, 20, 30}
	got, err := Chunk(in, 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []customInts{{10, 20}, {30}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestChunkSeqEarlyStop(t *testing.T) {
	seq, err := ChunkSeq([]int{1, 2, 3, 4, 5, 6}, 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var collected [][]int
	for c := range seq {
		collected = append(collected, c)
		break
	}
	want := [][]int{{1, 2}}
	if !reflect.DeepEqual(collected, want) {
		t.Fatalf("got %v, want %v", collected, want)
	}
}

func ExampleChunk() {
	batches, err := Chunk([]string{"a", "b", "c", "d", "e"}, 2)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(batches)
	// Output: [[a b] [c d] [e]]
}
