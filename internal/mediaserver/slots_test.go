package mediaserver

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// slowPosters is a server whose images take their time.
type slowPosters struct {
	*fakeAdapter

	takes time.Duration
}

func (s *slowPosters) ItemImage(ctx context.Context, _ string, _ core.ItemImageType, _ int, _ string) (core.ItemImage, error) {
	select {
	case <-time.After(s.takes):
		return core.ItemImage{Body: []byte("image"), ContentType: "image/png"}, nil
	case <-ctx.Done():
		return core.ItemImage{}, ctx.Err()
	}
}

// openPosters is a page that asks for its posters together.
func openPosters(t *testing.T, service *Service, id string, count int) <-chan error {
	t.Helper()
	done := make(chan error, count)
	for range count {
		go func() { done <- itemImage(t.Context(), service, id) }()
	}
	synctest.Wait()
	return done
}

// Somebody opens a library while another page loads its posters. The list gets the next place,
// also when more images wait than may.
func TestAListComesBeforeTheImagesThatWait(t *testing.T) {
	const takes = 250 * time.Millisecond
	for name, posters := range map[string]int{"each place is taken": maxConcurrentCallsPerServer, "a page of 50 posters": 50, "two pages": 100} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store, service := newTestService(t, fixedAdapterFactory{adapter: &slowPosters{fakeAdapter: &fakeAdapter{}, takes: takes}})
				seedEncryptedRecord(t, store, service)
				id := store.records[0].ID
				images := openPosters(t, service, id, posters)
				asked := time.Now()
				if _, err := service.Libraries(t.Context(), id); err != nil {
					t.Errorf("the list: %v", err)
				}
				if waited := time.Since(asked); waited != takes {
					t.Errorf("the list waited %s, want the rest of one poster, %s", waited, takes)
				}
				loaded := 0
				for range posters {
					if err := <-images; err == nil {
						loaded++
					}
				}
				if want := min(posters, 4*int(imageSlotWait/takes)); loaded < want {
					t.Errorf("%d posters came, want %d at least: the list must not cost a page its images", loaded, want)
				}
				assertLimiterIdle(t, service, id)
			})
		})
	}
}

// Each answer that a person waits for waits for a place, and no longer than the operation of
// its route leaves time for.
func TestEachCallForAPersonWaitsBriefly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := newBusyServer(t)
		target := core.PlaybackSessionTarget{}
		for name, test := range map[string]struct {
			call func(context.Context) error
			want time.Duration
		}{
			"libraries":     {func(ctx context.Context) error { _, err := busy.Libraries(ctx, busy.id); return err }, personSlotWait},
			"users":         {func(ctx context.Context) error { _, err := busy.Users(ctx, busy.id); return err }, personSlotWait},
			"test":          {func(ctx context.Context) error { _, err := busy.Probe(ctx, busy.id); return err }, personSlotWait},
			"managed users": {func(ctx context.Context) error { _, err := busy.ManagedUsers(ctx, busy.id); return err }, personSlotWait},
			"user of a link": {func(ctx context.Context) error {
				_, _, _, err := busy.FindUserByID(ctx, busy.id, "user")
				return err
			}, personSlotWait},
			"stop a playback":     {func(ctx context.Context) error { return busy.StopSession(ctx, busy.id, target) }, personSlotWait},
			"message to a player": {func(ctx context.Context) error { return busy.MessageSession(ctx, busy.id, target, "Hi") }, personSlotWait},
			"image":               {func(ctx context.Context) error { return itemImage(ctx, busy.Service, busy.id) }, imageSlotWait},
			"sign-in":             {func(ctx context.Context) error { _, err := busy.AuthenticateUser(ctx, busy.id, "a", "b"); return err }, signInSlotWait},
			"signup":              {func(ctx context.Context) error { _, _, err := busy.AcquireUserProvisioner(ctx, busy.id); return err }, signInSlotWait},
			"match by name": {func(ctx context.Context) error {
				_, _, _, err := busy.FindUserByName(ctx, busy.id, "alice")
				return err
			}, 0},
			"states of users": {func(ctx context.Context) error { _, err := busy.MediaUserStatuses(ctx, busy.id); return err }, 0},
		} {
			asked := time.Now()
			assertSaturated(t, test.call(t.Context()))
			if waited := time.Since(asked); waited != test.want {
				t.Errorf("%s waited %s, want %s", name, waited, test.want)
			}
		}
		busy.free(maxConcurrentCallsPerServer)
		assertLimiterIdle(t, busy.Service, busy.id)
	})
}
