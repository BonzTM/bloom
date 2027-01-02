package mediaserver

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// These tests run on the clock of synctest, so each wait has its real length.

// busyServer is a server whose slots are all taken.
type busyServer struct {
	*Service
	id    string
	calls []*adapterCall
}

func newBusyServer(t *testing.T) *busyServer {
	t.Helper()
	store, service := newTestService(t, fakeFactory{adapter: &fakeAdapter{image: core.ItemImage{ContentType: "image/png"}}})
	seedEncryptedRecord(t, store, service)
	busy := &busyServer{Service: service, id: store.records[0].ID}
	for range maxConcurrentCallsPerServer {
		call, err := service.adapter(t.Context(), busy.id, "fill")
		if err != nil {
			t.Fatalf("fill the slots: %v", err)
		}
		busy.calls = append(busy.calls, call)
	}
	return busy
}

// free releases some of the slots.
func (b *busyServer) free(count int) {
	for _, call := range b.calls[:count] {
		call.release()
	}
	b.calls = b.calls[count:]
}

// start runs one background call and returns its result later.
func (b *busyServer) start(ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := b.Background().Libraries(ctx, b.id)
		done <- err
	}()
	return done
}

func finished(done <-chan error) bool {
	synctest.Wait()
	return len(done) > 0
}

func TestBackgroundCallWaitsLongerThanAPageCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := newBusyServer(t)
		background := busy.start(t.Context())
		asked := time.Now()
		_, err := busy.Libraries(t.Context(), busy.id)
		assertSaturated(t, err)
		if time.Since(asked) != personSlotWait {
			t.Fatalf("the page call waited %s", time.Since(asked))
		}
		time.Sleep(core.BackgroundSlotWait - personSlotWait - time.Second)
		if finished(background) {
			t.Fatal("the background call ended before a slot was free")
		}
		busy.free(maxConcurrentCallsPerServer)
		if !finished(background) {
			t.Fatal("the background call did not take the free slot")
		}
		if err := <-background; err != nil {
			t.Fatalf("background call: %v", err)
		}
		assertLimiterIdle(t, busy.Service, busy.id)
	})
}

// A slot that becomes free goes to the picture that waits, then stays free for a page
// call, and only the next one goes to the background call, which came first.
func TestBackgroundCallGivesWayToPeople(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := newBusyServer(t)
		background := busy.start(t.Context())
		synctest.Wait()
		picture := make(chan error, 1)
		go func() { picture <- itemImage(t.Context(), busy.Service, busy.id) }()
		synctest.Wait()
		busy.free(1)
		if !finished(picture) || finished(background) {
			t.Fatal("the free slot did not go to the picture")
		}
		if _, err := busy.Libraries(t.Context(), busy.id); err != nil {
			t.Fatalf("a page call beside a waiting background call: %v", err)
		}
		if finished(background) {
			t.Fatal("the background call took the last free slot")
		}
		busy.free(1)
		if !finished(background) {
			t.Fatal("the background call did not take the second free slot")
		}
		busy.free(2)
		if err := errors.Join(<-picture, <-background); err != nil {
			t.Fatal(err)
		}
		assertLimiterIdle(t, busy.Service, busy.id)
	})
}

func TestBackgroundCallTakesTheLastSlotWhenItsWaitEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := newBusyServer(t)
		background := busy.start(t.Context())
		synctest.Wait()
		busy.free(1)
		time.Sleep(core.BackgroundSlotWait)
		if !finished(background) {
			t.Fatal("the background call still waits")
		}
		if err := <-background; err != nil {
			t.Fatalf("background call: %v", err)
		}
		busy.free(3)
		assertLimiterIdle(t, busy.Service, busy.id)
	})
}

func TestBackgroundCallIsBusyWhenNoSlotBecomesFree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := newBusyServer(t)
		asked := time.Now()
		assertSaturated(t, <-busy.start(t.Context()))
		if took := time.Since(asked); took != core.BackgroundSlotWait {
			t.Fatalf("the background call waited %s, want %s", took, core.BackgroundSlotWait)
		}
		// With a deadline it stops in time for the call itself.
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		asked = time.Now()
		assertSaturated(t, <-busy.start(ctx))
		if took := time.Since(asked); took != 3*time.Second {
			t.Fatalf("the background call with a deadline waited %s, want 3s", took)
		}
		busy.free(4)
		assertLimiterIdle(t, busy.Service, busy.id)
	})
}

// slowReader takes its time to find the stored key.
type slowReader struct {
	core.MediaServerReader
	takes time.Duration
}

func (r slowReader) GetMediaServer(ctx context.Context, id string) (core.MediaServerRecord, error) {
	time.Sleep(r.takes)
	return r.MediaServerReader.GetMediaServer(ctx, id)
}

// The time for the call itself is kept also when the lookup of the key was slow.
func TestBackgroundWaitKeepsTimeForTheCallAfterASlowLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := newBusyServer(t)
		busy.reader = slowReader{MediaServerReader: busy.reader, takes: 4 * time.Second}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		asked := time.Now()
		assertSaturated(t, <-busy.start(ctx))
		if took := time.Since(asked); took != 5*time.Second {
			t.Fatalf("gave up after %s, want 5s, which leaves 5s for a call", took)
		}
		busy.free(4)
		assertLimiterIdle(t, busy.Service, busy.id)
	})
}

// Each failure from before the call says that the server was not asked.
func TestFailuresBeforeTheCallSayThatNobodyWasAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := newBusyServer(t)
		stopped, cancel := context.WithCancel(t.Context())
		waiting := busy.start(stopped)
		synctest.Wait()
		cancel()
		_, unknown := busy.Background().Libraries(t.Context(), "unknown")
		for name, err := range map[string]error{"busy": <-busy.start(t.Context()), "stopped": <-waiting, "unknown": unknown} {
			if !core.WasNotAsked(err) {
				t.Errorf("%s = %v, want it marked", name, err)
			}
		}
		busy.free(4)
	})
	store, service := newTestService(t, fakeFactory{adapter: &fakeAdapter{librariesErr: errors.New("down")}})
	seedEncryptedRecord(t, store, service)
	if _, err := service.Background().Libraries(t.Context(), store.records[0].ID); err == nil || core.WasNotAsked(err) {
		t.Errorf("a failed call = %v, want it not marked", err)
	}
}

func TestBackgroundWaitEndsWithTheWorkerOrTheServer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := newBusyServer(t)
		ctx, cancel := context.WithCancel(t.Context())
		stopped := busy.start(ctx)
		synctest.Wait()
		cancel()
		if !finished(stopped) {
			t.Fatal("the wait went on after the worker stopped")
		}
		if err := <-stopped; !errors.Is(err, context.Canceled) {
			t.Fatalf("stopped call = %v, want context.Canceled", err)
		}
		deleted := busy.start(t.Context())
		synctest.Wait()
		if _, err := busy.Delete(t.Context(), busy.id); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		busy.free(4)
		if err := <-deleted; !errors.Is(err, core.ErrNotFound) {
			t.Fatalf("call to a deleted server = %v, want ErrNotFound", err)
		}
	})
}

// Run with the race detector: a slot can become free at the moment when a call
// begins to wait for it.
func TestBackgroundGrantMeetsTheBeginningOfAWait(t *testing.T) {
	store, service := newTestService(t, fakeFactory{adapter: &fakeAdapter{}})
	seedEncryptedRecord(t, store, service)
	id := store.records[0].ID
	var workers sync.WaitGroup
	for range 12 {
		workers.Go(func() {
			for range 300 {
				if _, err := service.Background().Libraries(t.Context(), id); err != nil {
					t.Errorf("background call: %v", err)
				}
			}
		})
	}
	workers.Wait()
	assertLimiterIdle(t, service, id)
}

// The background calls have a queue of their own, and it is bounded.
func TestBackgroundQueueIsBoundedAndSeparate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := newBusyServer(t)
		waiting := make([]<-chan error, 0, maxWaitingCalls[backgroundCall])
		for range maxWaitingCalls[backgroundCall] {
			waiting = append(waiting, busy.start(t.Context()))
		}
		synctest.Wait()
		asked := time.Now()
		assertSaturated(t, <-busy.start(t.Context()))
		if time.Since(asked) != 0 {
			t.Fatal("a call beyond the bound waited")
		}
		busy.adapters.mu.Lock()
		limiter := busy.adapters.limiters[busy.id]
		queued := len(limiter.waiting[personCall]) + len(limiter.waiting[imageCall])
		busy.adapters.mu.Unlock()
		if queued != 0 {
			t.Fatalf("background calls hold %d places in the queues of the people", queued)
		}
		busy.free(4)
		for _, done := range waiting {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		assertLimiterIdle(t, busy.Service, busy.id)
	})
}

// Each operation of a worker waits for long, and its twin for people briefly.
func TestEveryBackgroundOperationWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := newBusyServer(t)
		worker := busy.Background()
		for name, call := range map[string]func(context.Context) error{
			"libraries":   func(ctx context.Context) error { _, err := worker.Libraries(ctx, busy.id); return err },
			"users":       func(ctx context.Context) error { _, err := worker.Users(ctx, busy.id); return err },
			"provisioner": func(ctx context.Context) error { _, _, err := worker.AcquireUserProvisioner(ctx, busy.id); return err },
			"sessions":    func(ctx context.Context) error { _, err := worker.ListSessions(ctx, busy.id); return err },
			"history":     func(ctx context.Context) error { _, err := worker.PlaybackReporting(ctx, busy.id, 0, 1); return err },
			"items": func(ctx context.Context) error {
				_, err := worker.CatalogItems(ctx, busy.id, "library", 0, 1)
				return err
			},
			"item ids": func(ctx context.Context) error { _, err := worker.CatalogItemIDs(ctx, busy.id, nil); return err },
			"user data": func(ctx context.Context) error {
				_, err := worker.CatalogUserData(ctx, busy.id, "user", nil)
				return err
			},
			"library of item": func(ctx context.Context) error { _, _, err := worker.ResolveLibrary(ctx, busy.id, "item"); return err },
		} {
			asked := time.Now()
			assertSaturated(t, call(t.Context()))
			if took := time.Since(asked); took != core.BackgroundSlotWait {
				t.Errorf("%s waited %s, want %s", name, took, core.BackgroundSlotWait)
			}
		}
		busy.free(4)
	})
}
