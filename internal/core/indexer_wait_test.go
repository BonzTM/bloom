package core

import (
	"slices"
	"testing"
	"time"
)

func TestIndexerWait(t *testing.T) {
	t.Parallel()
	got := make([]int, 0, 9)
	for failures := range 9 {
		got = append(got, int(IndexerWait(failures)/time.Minute))
	}
	if want := []int{1, 1, 5, 10, 20, 40, 60, 60, 60}; !slices.Equal(got, want) {
		t.Errorf("waits = %v minutes, want %v", got, want)
	}
}
