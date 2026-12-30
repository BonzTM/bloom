package core

import (
	"context"
	"errors"
	"log/slog"
	"testing"
)

type fakeRecorder struct {
	epoch     int64
	answers   []MediaUserStatusAnswer
	epochErr  error
	recordErr error
}

func (f *fakeRecorder) MediaSignInEpoch(context.Context, string) (int64, error) {
	return f.epoch, f.epochErr
}

func (f *fakeRecorder) RecordMediaUserStatuses(_ context.Context, answer MediaUserStatusAnswer) error {
	f.answers = append(f.answers, answer)
	return f.recordErr
}

func TestMediaStatusKeeperRecordsTheEpochFromBeforeTheQuestion(t *testing.T) {
	records, clock := &fakeRecorder{epoch: 7}, &stepClock{}
	servers := &fakeStatuses{disabled: map[string]bool{"mia": true}, during: func() { records.epoch++ }}
	keeper, err := NewMediaStatusKeeper(servers, records, clock, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewMediaStatusKeeper: %v", err)
	}
	records.recordErr = errors.New("database busy")
	answer, err := keeper.MediaUserStatuses(t.Context(), "server")
	if err != nil || !answer["mia"] || len(records.answers) != 1 || records.answers[0].Epoch != 7 {
		t.Fatalf("answer = %v, %v; recorded %+v", answer, err, records.answers)
	}
	servers.disabled = map[string]bool{}
	if _, err = keeper.MediaUserStatuses(t.Context(), "server"); err != nil || len(records.answers) != 1 {
		t.Fatalf("an empty list was recorded: %v, %+v", err, records.answers)
	}
	servers.err = errors.New("down")
	if _, err = keeper.MediaUserStatuses(t.Context(), "server"); err == nil || len(records.answers) != 1 {
		t.Fatalf("a failure = %v, %+v", err, records.answers)
	}
	if _, err = NewMediaStatusKeeper(nil, records, clock, nil); err == nil {
		t.Fatal("missing dependencies are accepted")
	}
}
