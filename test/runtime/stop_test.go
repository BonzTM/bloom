//go:build runtime

package runtime_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

// stopChecks restart Bloom at the two moments in which a channel has a message and Bloom
// has not stored that yet.
var stopChecks = []struct {
	name string
	run  func(context.Context, *testing.T, *site, *standin.Webhook)
}{
	{"restart-during-a-slow-send", checkStopDuringSend},
	{"restart-while-the-database-is-busy", checkStopBeforeStore},
}

func TestStop(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	ctx := expect(t, len(stopChecks)*len(strings.Split(*engines, ",")), 6*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newSite(ctx, t, engine, "stop-"+engine, *binary)
			channel, err := standin.NewSlowWebhook(ctx, *address)
			if err != nil {
				t.Fatal(err)
			}
			s.closeLater(t, "slow-webhook", channel.Server)
			s.do(ctx, t, http.StatusCreated, "slow-channel", http.MethodPost, "/notification-channels", object{
				"kind": "webhook", "name": "Slow", "enabled": true, "subscriptions": []string{"created"},
				"subject_template": "", "body_template": "", "webhook": object{
					"url": channel.URL + "/message", "shared_secret": "stand-in-webhook-secret", "allow_insecure": true, "allow_private": true,
				},
			}, nil)
			for _, check := range stopChecks {
				t.Run(check.name, func(t *testing.T) {
					t.Cleanup(func() { record(t, s.evidence) })
					check.run(ctx, t, s, channel)
				})
			}
		})
	}
}

// checkStopDuringSend: the operator restarts Bloom while the channel takes its time.
func checkStopDuringSend(ctx context.Context, t *testing.T, s *site, channel *standin.Webhook) {
	t.Helper()
	stopped := make(chan error, 1)
	channel.Next(func() {
		go func() { stopped <- s.bloom.Stop() }()
		time.Sleep(time.Second)
	})
	s.restartedOnce(ctx, t, channel, s.ask(ctx, t, "movie", 1201), stopped)
}

// checkStopBeforeStore: another program writes to the database, as a backup or an
// operator does. So Bloom waits with the answer of the channel, and then it is restarted.
func checkStopBeforeStore(ctx context.Context, t *testing.T, s *site, channel *standin.Webhook) {
	t.Helper()
	pool := s.open(t)
	defer func() { closeIt(t, pool.Close) }()
	stopped := make(chan error, 1)
	channel.Next(func() {
		tx, err := pool.BeginTx(ctx, nil)
		if err == nil {
			_, err = tx.ExecContext(ctx, "UPDATE notification_outbox SET last_error = last_error")
		}
		if err != nil {
			stopped <- err
			return
		}
		go func() {
			time.Sleep(300 * time.Millisecond) // The channel has answered, and Bloom wants to store it.
			go func() { stopped <- s.bloom.Stop() }()
			time.Sleep(time.Second)
			if err := tx.Commit(); err != nil {
				t.Error(err)
			}
		}()
	})
	s.restartedOnce(ctx, t, channel, s.ask(ctx, t, "movie", 1202), stopped)
}

// restartedOnce starts Bloom again, and waits until the lease of 30 seconds is over. A
// message that Bloom did not note as sent goes out again then.
func (s *site) restartedOnce(ctx context.Context, t *testing.T, channel *standin.Webhook, request string, stopped <-chan error) {
	t.Helper()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(shortPass):
		t.Fatal("the message did not reach the channel, or Bloom did not stop")
	}
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	select {
	case <-time.After(36 * time.Second):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var ids []string
	for _, call := range channel.Calls(http.MethodPost, "/message") {
		var got struct {
			Request  string `json:"request_id"`
			Delivery string `json:"delivery_id"`
		}
		if err := json.Unmarshal([]byte(call.Body), &got); err != nil {
			t.Fatal(err)
		}
		if got.Request == request {
			ids = append(ids, got.Delivery)
		}
	}
	if len(ids) != 1 {
		t.Errorf("the channel got the message %d times, want once: %q", len(ids), ids)
	}
}
