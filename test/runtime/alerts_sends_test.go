//go:build runtime

package runtime_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

// TestStuckSends is OP-6 for three download clients, on an installation where no other check
// leaves a send behind. One refuses each release, the answer of the second one is lost, and a
// setting of the third one stops each release.
func TestStuckSends(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	ctx := expect(t, len(strings.Split(*engines, ",")), 10*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newDownloadSite(ctx, t, engine, "stuck-sends")
			t.Cleanup(func() { record(t, s.evidence) })
			checkStuckSends(ctx, t, s)
		})
	}
}

func checkStuckSends(ctx context.Context, t *testing.T, s *downloadSite) {
	t.Helper()
	const refuses, loses = "sabnzbd", "nzbget"
	s.addAlertChannel(ctx, t, "alerts-wanted", true)
	s.addAlertChannel(ctx, t, "alerts-off", false)
	s.downloadClients.Fault(refuses, standin.AddRefused)
	s.downloadClients.Fault(loses, standin.AddHiddenAccepted)
	s.refusedSend(ctx, t, refuses)
	s.refusedSend(ctx, t, refuses)
	unclear := s.send(ctx, t, loses, 1)
	s.until(ctx, t, "its answer is lost", unclear.ID, "uncertain")
	time.Sleep(35 * time.Second) // Two looks at the alerts, and a pass of the sender.
	if err := s.gotAlerts()(ctx); err != nil {
		t.Errorf("2 refused releases, and a send that is uncertain for less than a minute: %v", err)
	}
	s.refusedSend(ctx, t, refuses)
	s.wait(ctx, t, minutePass, "the third refusal in a row", s.gotAlerts("alert.opened"))
	s.openAlertOf(ctx, t, refuses, "refused", true)
	s.count(ctx, t, loses, "opened_at IS NULL", 10*time.Minute-time.Second)
	s.wait(ctx, t, minutePass, "uncertain for 10 minutes", s.gotAlerts("alert.opened", "alert.opened"))
	s.openAlertOf(ctx, t, loses, "uncertain", true)

	s.downloadClients.Fault(refuses, "")
	s.downloadClients.Fault(loses, "")
	s.until(ctx, t, "the client takes a release again", s.send(ctx, t, refuses, 1).ID, "following")
	s.do(ctx, t, http.StatusOK, "give-up", http.MethodPost, downloadsPath+"/"+unclear.ID+"/give-up", nil, nil)
	for _, name := range []string{refuses, loses} {
		s.count(ctx, t, name, "quiet = TRUE", 15*time.Minute-time.Second)
	}
	s.wait(ctx, t, minutePass, "both end", s.gotAlerts("alert.opened", "alert.opened", "alert.ended", "alert.ended"))
	s.openAlertOf(ctx, t, refuses, "refused", false)
	s.checkTakesNothing(ctx, t)
	s.assertSendMessages(t, refuses, loses, "qbittorrent")
}

// checkTakesNothing: qBittorrent can be reached, and a setting there stops every torrent.
func (s *downloadSite) checkTakesNothing(ctx context.Context, t *testing.T) {
	t.Helper()
	const stops = "qbittorrent"
	before := []string{"alert.opened", "alert.opened", "alert.ended", "alert.ended"}
	s.downloadClients.Merges(true)
	waits := s.send(ctx, t, stops, 1)
	s.wait(ctx, t, shortPass, "the setting stops it", func(ctx context.Context) error {
		now, err := s.inPhase(ctx, waits.ID, "waiting")
		if err == nil && now.Reason != "merges_trackers" {
			err = fmt.Errorf("the reason is %q", now.Reason)
		}
		return err
	})
	s.count(ctx, t, stops, "opened_at IS NULL", 10*time.Minute-time.Second)
	s.wait(ctx, t, minutePass, "it took nothing for 10 minutes", s.gotAlerts(append(before, "alert.opened")...))
	s.openAlertOf(ctx, t, stops, "takes_nothing", true)
	s.downloadClients.Merges(false)
	s.later(ctx, t)
	s.until(ctx, t, "somebody changed the setting", waits.ID, "following")
	s.count(ctx, t, stops, "quiet = TRUE", 15*time.Minute-time.Second)
	s.wait(ctx, t, minutePass, "it takes releases again", s.gotAlerts(append(before, "alert.opened", "alert.ended")...))
	s.openAlertOf(ctx, t, stops, "takes_nothing", false)
}

// refusedSend waits for the third refusal of one release. The clock moves between the tries.
func (s *downloadSite) refusedSend(ctx context.Context, t *testing.T, kind string) {
	t.Helper()
	sent := s.send(ctx, t, kind, 0)
	s.wait(ctx, t, minutePass, "the client refused it 3 times", func(ctx context.Context) error {
		s.later(ctx, t)
		_, err := s.inPhase(ctx, sent.ID, "failed")
		return err
	})
	if got := s.until(ctx, t, "refused", sent.ID, "failed"); got.Reason != "rejected" {
		t.Errorf("the reason is %q", got.Reason)
	}
}

// assertSendMessages: each message names its client, and nothing of a release or an address.
func (s *downloadSite) assertSendMessages(t *testing.T, clients ...string) {
	t.Helper()
	if others, err := alertMessages(s.webhook, "/alerts-off"); err != nil || len(others) != 0 {
		t.Errorf("the channel without alerts got %+v, %v", others, err)
	}
	found, err := alertMessages(s.webhook, "/alerts-wanted")
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range found {
		if !slices.Contains(clients, message.Title) || !strings.Contains(message.body, "sends_stuck") {
			t.Errorf("an unexpected message: %s", message.body)
		}
		for _, secret := range []string{"Release", "release", "bloom-", "http", standin.ClientKey, standin.ClientPassword, standin.IndexerKey} {
			if strings.Contains(message.body, secret) {
				t.Errorf("a message has %q: %s", secret, message.body)
			}
		}
	}
}
