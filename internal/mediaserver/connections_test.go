package mediaserver

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func TestCheckConnectionKeepsTheClassifiedFailure(t *testing.T) {
	failure := &core.MediaServerError{Kind: core.MediaServerUnauthorized}
	adapter := &fakeAdapter{}
	store, service := newTestService(t, fakeFactory{adapter: adapter})
	seedEncryptedRecord(t, store, service)
	adapter.probeErr = failure
	connections, err := service.Connections(t.Context())
	want := core.Connection{Kind: core.ConnectionMediaServer, ID: store.records[0].ID, Name: store.records[0].Name}
	if err != nil || len(connections) != 1 || connections[0] != want {
		t.Fatalf("Connections = %+v, %v, want %+v", connections, err, want)
	}
	if err := service.CheckConnection(t.Context(), want.ID); !errors.Is(err, failure) {
		t.Errorf("CheckConnection = %v, want the classified failure", err)
	}
}

// The slots are Bloom's own limit. A check that waits for one says nothing
// about the server.
func TestCheckConnectionDoesNotNeedASlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		adapter, service, id := newBlockedImageService(t)
		errs := make(chan error, maxConcurrentCallsPerServer)
		fillImageSlots(t, service, id, adapter, errs)
		setQueuedCalls(service, id, maxWaitingCalls[imageCall])
		started := time.Now()
		if err := service.CheckConnection(context.Background(), id); err != nil {
			t.Errorf("CheckConnection while every slot and the queue are full: %v", err)
		}
		if took := time.Since(started); took != 0 {
			t.Errorf("the check waited for %s", took)
		}
		assertSaturated(t, itemImage(context.Background(), service, id)) // The limit still holds for the others.
		setQueuedCalls(service, id, 0)
		finishImageSlots(t, adapter, errs)
		assertLimiterIdle(t, service, id)
	})
}

// Only an error of the server itself has the type that says so.
func TestCheckConnectionDoesNotBlameTheServerForTheDatabase(t *testing.T) {
	store, service := newTestService(t, fakeFactory{adapter: &fakeAdapter{}})
	seedEncryptedRecord(t, store, service)
	store.getErr = context.DeadlineExceeded
	err := service.CheckConnection(t.Context(), store.records[0].ID)
	if _, blamed := errors.AsType[*core.MediaServerError](err); blamed || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("CheckConnection = %v, want the failure of the database as it is", err)
	}
}
