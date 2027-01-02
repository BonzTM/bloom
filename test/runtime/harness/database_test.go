package harness

import (
	"context"
	"errors"
	"testing"
)

func TestServersStartInTurn(t *testing.T) {
	t.Parallel()
	places := make(turns, 1)
	leave, err := places.take(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	interrupted, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := places.take(interrupted); !errors.Is(err, context.Canceled) {
		t.Errorf("a second start during an interrupt gets %v", err)
	}
	leave()
	if _, err := places.take(t.Context()); err != nil {
		t.Errorf("a start after another one ended gets %v", err)
	}
}
