//go:build runtime

package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// alertMessage is what a channel gets about an alert.
type alertMessage struct {
	Event    string `json:"event_type"`
	Delivery string `json:"delivery_id"`
	Alert    string `json:"alert_id"`
	Title    string
	Reason   string
	body     string
}

func alertMessages(server *standin.Server, path string) ([]alertMessage, error) {
	var found []alertMessage
	for _, call := range server.Calls(http.MethodPost, path) {
		next := alertMessage{body: call.Body}
		if err := json.Unmarshal([]byte(call.Body), &next); err != nil {
			return nil, fmt.Errorf("read message: %w", err)
		}
		if strings.HasPrefix(next.Event, "alert.") {
			found = append(found, next)
		}
	}
	return found, nil
}

// addAlertChannel uses its own path, so that its messages are apart from the others.
func (s *site) addAlertChannel(ctx context.Context, t *testing.T, name string, wants bool) (id string) {
	t.Helper()
	var saved struct{ ID string }
	s.do(ctx, t, http.StatusCreated, name, http.MethodPost, "/notification-channels", object{
		"kind": "webhook", "name": name, "enabled": true, "subscriptions": []string{"failed"}, "health_alerts": wants,
		"subject_template": "", "body_template": "", "webhook": object{
			"url": s.webhook.URL + "/" + name, "shared_secret": "stand-in-alert-secret", "allow_insecure": true, "allow_private": true,
		},
	}, &saved)
	return saved.ID
}

// count moves the time that Bloom counted for the alert of a service, because 10 and 15
// minutes are too long to wait here. The time itself is proven in internal/runtime.
func (s *site) count(ctx context.Context, t *testing.T, name, state string, passed time.Duration) {
	t.Helper()
	s.wait(ctx, t, 2*time.Minute, "the alert is "+state, func(ctx context.Context) error {
		moved, err := records.Exec(ctx, s.database.Driver, s.database.DSN,
			fmt.Sprintf("UPDATE alerts SET counted_ms = %d WHERE name = '%s' AND %s", passed.Milliseconds(), name, state))
		if err == nil && moved != 1 {
			err = fmt.Errorf("moved %d alerts, want 1", moved)
		}
		return err
	})
}

// checkAlerts is OP-6 for a download manager: one message when it fails for long, one
// when it works again, and none to a channel that does not want them.
func checkAlerts(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	const name = "Alert films"
	manager, err := standin.NewManager(ctx, *address, "radarr")
	if err != nil {
		t.Fatal(err)
	}
	s.closeLater(t, "alert-radarr", manager.Server)
	s.addAlertChannel(ctx, t, "alerts-wanted", true)
	s.addAlertChannel(ctx, t, "alerts-off", false)
	s.do(ctx, t, http.StatusCreated, "alert-manager", http.MethodPost, "/download-managers", object{
		"kind": "radarr", "name": name, "base_url": manager.URL, "api_key": standin.ManagerKey, "allow_insecure": true,
	}, nil)
	manager.Hang()
	s.count(ctx, t, name, "opened_at IS NULL", 10*time.Minute-time.Second)
	s.wait(ctx, t, minutePass, "the alert opens", s.gotAlerts("alert.opened"))
	s.openAlert(ctx, t, name, true)
	if err := manager.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	s.count(ctx, t, name, "quiet = TRUE", 15*time.Minute-time.Second)
	s.wait(ctx, t, minutePass, "the alert ends", s.gotAlerts("alert.opened", "alert.ended"))
	s.openAlert(ctx, t, name, false)
	time.Sleep(20 * time.Second) // One more look, and many passes of the sender.
	if err := s.gotAlerts("alert.opened", "alert.ended")(ctx); err != nil {
		t.Errorf("after more passes: %v", err)
	}
	if others, err := alertMessages(s.webhook, "/alerts-off"); err != nil || len(others) != 0 {
		t.Errorf("the channel without alerts got %+v, %v", others, err)
	}
	s.noSecretIn(t, name, manager.URL)
}

func (s *site) gotAlerts(events ...string) func(context.Context) error {
	return func(context.Context) error {
		found, err := alertMessages(s.webhook, "/alerts-wanted")
		got := make([]string, 0, len(found))
		for _, message := range found {
			got = append(got, message.Event)
		}
		if err == nil && strings.Join(got, " ") != strings.Join(events, " ") {
			err = fmt.Errorf("the messages are %q, want %q", got, events)
		}
		return err
	}
}

func (s *site) openAlert(ctx context.Context, t *testing.T, name string, want bool) {
	t.Helper()
	s.openAlertOf(ctx, t, name, "unreachable", want)
}

func (s *site) openAlertOf(ctx context.Context, t *testing.T, name, reason string, want bool) {
	t.Helper()
	var open struct {
		Items []struct{ Name, Reason string }
	}
	s.do(ctx, t, http.StatusOK, fmt.Sprint("alerts-", want), http.MethodGet, "/alerts", nil, &open)
	found := false
	for _, alert := range open.Items {
		found = found || alert.Name == name && alert.Reason == reason
	}
	if found != want {
		t.Errorf("open alerts = %+v, want %q in it: %t", open.Items, name, want)
	}
	if err := s.member.Expect(ctx, http.StatusForbidden, "alerts-member", http.MethodGet, "/alerts", nil, nil); err != nil {
		t.Error(err)
	}
}

// noSecretIn searches the messages, and finds the name of the service as its control.
func (s *site) noSecretIn(t *testing.T, name, address string) {
	t.Helper()
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	found, err := alertMessages(s.webhook, "/alerts-wanted")
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range found {
		if !strings.Contains(message.body, name) {
			t.Errorf("a message does not name the service: %s", message.body)
		}
		for _, secret := range []string{parsed.Hostname(), ":" + parsed.Port(), standin.ManagerKey, standin.IndexerKey, "stand-in-alert-secret", "admin", "member", "http"} {
			if strings.Contains(message.body, secret) {
				t.Errorf("a message has %q: %s", secret, message.body)
			}
		}
	}
}

// fillAlerts leaves an open alert that no version touches. A version without alerts has none.
func (s *site) fillAlerts(ctx context.Context, t *testing.T) {
	t.Helper()
	if !olderHas(t, "/alerts") {
		return
	}
	for _, statement := range openAlert {
		if changed, err := records.Exec(ctx, s.database.Driver, s.database.DSN, statement); err != nil || changed != 1 {
			t.Fatalf("leave an alert: %d rows, %v", changed, err)
		}
	}
}

// The alerts that the newer version leaves behind before the step back.
const (
	openAlertID    = "00000000-0000-4000-8000-00000000a001"
	waitingAlertID = "00000000-0000-4000-8000-00000000a002"
	alertDelivery  = "00000000-0000-4000-8000-00000000a003"
)

// leaveAlerts leaves an open alert whose first message waits for its channel, and one
// that is not open yet. Radarr works again, and only a minute is left until the end.
func (s *site) leaveAlerts(ctx context.Context, t *testing.T) {
	t.Helper()
	if olderHas(t, "/alerts") {
		return // It would go on with them. What it must leave alone are the alerts that it does not know.
	}
	const at = "'2026-03-04T05:06:07.000000Z'"
	payload := `{"event_type":"alert.opened","alert_id":"` + openAlertID + `","alert_kind":"service_fails","alert_since":"2026-03-04T05:06:07Z",` +
		`"title":"radarr","reason":"unreachable","occurred_at":"2026-03-04T05:16:07Z"}`
	for _, statement := range []string{
		"UPDATE notification_channels SET health_alerts = TRUE WHERE name = 'Stand-in'",
		"INSERT INTO alerts (id, kind, subject, name, reason, since, opened_at, quiet, counted_ms) VALUES ('" + openAlertID +
			"', 'service_fails', 'download_manager " + s.managers["movie"] + "', 'radarr', 'unreachable', " + at + ", " + at + ", TRUE, 840000)",
		"INSERT INTO alerts (id, kind, subject, name, reason, since, quiet, counted_ms) VALUES ('" + waitingAlertID +
			"', 'service_fails', 'download_manager " + s.managers["series"] + "', 'sonarr', 'unreachable', " + at + ", FALSE, 300000)",
		"INSERT INTO alert_channels (alert_id, channel_id, message_id) SELECT '" + openAlertID + "', id, '" + alertDelivery + "' FROM notification_channels WHERE name = 'Stand-in'",
		"INSERT INTO notification_messages (id, channel_id, channel_kind, event_type, payload_json, status, next_attempt_at, created_at, updated_at) SELECT '" +
			alertDelivery + "', id, kind, 'alert.opened', '" + payload + "', 'pending', " + at + ", " + at + ", " + at + " FROM notification_channels WHERE name = 'Stand-in'",
	} {
		changed, err := records.Exec(ctx, s.database.Driver, s.database.DSN, strings.ReplaceAll(statement, "TRUE", map[string]string{"sqlite": "1", "postgres": "TRUE"}[s.database.Driver]))
		if err != nil || changed != 1 {
			t.Fatalf("%s: %d rows, %v", statement, changed, err)
		}
	}
}

// checkAlertsBack is OP-18 for alerts: the older version sends nothing about them, and
// keeps the open one, the one that waits, and the message.
func checkAlertsBack(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	if olderHas(t, "/alerts") {
		fmt.Printf("NOTE\t%s\tthe older version has alerts, so the step back to one without them is not checked\n", t.Name())
		return
	}
	if others := s.webhook.Calls(http.MethodPost, "/message"); len(others) == 0 {
		t.Error("the channel got no message at all, so its silence proves nothing")
	}
	if found, err := alertMessages(s.webhook, "/"); err != nil || len(found) != 0 {
		t.Errorf("the older version sent %+v, %v", found, err)
	}
	after := s.snapshot(ctx, t)
	for table, ids := range map[string][]string{"alerts": {openAlertID, waitingAlertID}, "notification_messages": {alertDelivery}} {
		for _, id := range ids {
			before, now := find(state.before[table], "id", id), find(after[table], "id", id)
			if before == nil || !maps.Equal(before, now) {
				t.Errorf("%s %s was %v and is %v", table, id, before, now)
			}
		}
	}
}

// checkAlertsUpAgain: after the next upgrade, which checkCalendarBack makes, the message
// that waited goes out, and then the one about the end.
func checkAlertsUpAgain(ctx context.Context, t *testing.T, s *site, _ *rollback) {
	t.Helper()
	if olderHas(t, "/alerts") {
		return // checkAlertsBack says so.
	}
	s.wait(ctx, t, 4*time.Minute, "the alert ends", func(context.Context) error {
		found, err := alertMessages(s.webhook, "/message")
		if err == nil && len(found) < 2 {
			err = errors.New("fewer than 2 messages")
		}
		return err
	})
	found, err := alertMessages(s.webhook, "/message")
	if err != nil || len(found) != 2 || found[0].Event != "alert.opened" || found[0].Delivery != alertDelivery ||
		found[1].Event != "alert.ended" || found[1].Alert != openAlertID {
		t.Errorf("messages after the upgrade = %+v, %v", found, err)
	}
}

// checkIndexerAlerts is OP-5 without its searches: every site of an operator is away, and
// the operator presses Test. The time itself is proven in internal/runtime.
func checkIndexerAlerts(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	const all = allIndexers
	s.addAlertChannel(ctx, t, "alerts-wanted", true)
	s.addAlertChannel(ctx, t, "alerts-off", false)
	var sites struct{ Items []indexerSite }
	s.do(ctx, t, http.StatusOK, "alert-sites", http.MethodGet, "/indexers/sites", nil, &sites)
	test := func(when string, want int, sites ...indexerSite) {
		t.Helper()
		for _, one := range sites {
			if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites/"+one.ID+"/test", nil); status != want {
				t.Fatalf("%s: the test of %s: %d %+v, want %d", when, one.Name, status, refused, want)
			}
		}
	}
	if err := s.indexer.Close(); err != nil {
		t.Fatal(err)
	}
	test("all are away", http.StatusUnprocessableEntity, sites.Items...)
	s.count(ctx, t, all, "opened_at IS NULL", 30*time.Minute-time.Second)
	s.wait(ctx, t, minutePass, "the alert opens", s.gotAlerts("alert.opened"))
	s.openAlertOf(ctx, t, all, "", true)
	if err := s.indexer.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	test("one works again", http.StatusOK, sites.Items[0])
	s.count(ctx, t, all, "quiet = TRUE", 15*time.Minute-time.Second)
	s.wait(ctx, t, minutePass, "the alert ends", s.gotAlerts("alert.opened", "alert.ended"))
	s.openAlertOf(ctx, t, all, "", false)
	test("all work again", http.StatusOK, sites.Items[1:]...)
	if others, err := alertMessages(s.webhook, "/alerts-off"); err != nil || len(others) != 0 {
		t.Errorf("the channel without alerts got %+v, %v", others, err)
	}
	s.noSecretIn(t, all, s.indexer.URL)
}
