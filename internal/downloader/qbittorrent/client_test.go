package qbittorrent

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

// DL-3: right data, and a reason of its own for each kind of wrong data.
func TestDL3EachWrongSettingHasItsReason(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		version  string
		change   func(*Config)
		setup    func(*standin)
		category string
		want     core.DownloadClientReason
		logins   int
	}{
		"a password":                   {category: "bloom-tv", logins: 1},
		"a key":                        {change: withKey(testKey), category: "bloom-tv"},
		"no category":                  {logins: 1},
		"an address without a login":   {setup: func(s *standin) { s.open = true }},
		"a wrong password":             {change: wrongPassword, want: core.DownloadClientWrongLogin, logins: 1},
		"a wrong password, 5.0.0":      {version: "5.0.0", change: wrongPassword, want: core.DownloadClientWrongLogin, logins: 1},
		"a wrong key":                  {change: withKey("qbt_wrong"), want: core.DownloadClientWrongKey},
		"a key before they exist":      {version: "5.0.0", change: withKey(testKey), want: core.DownloadClientWrongKey},
		"4.6.7":                        {version: "4.6.7", want: core.DownloadClientOldVersion, logins: 1},
		"5.0.0":                        {version: "5.0.0", logins: 1},
		"an unknown category":          {category: "films", want: core.DownloadClientUnknownCategory, logins: 1},
		"a category in other letters":  {category: "Bloom-TV", want: core.DownloadClientUnknownCategory, logins: 1},
		"a host name it does not know": {setup: func(s *standin) { s.hosts = true }, want: core.DownloadClientHostRefused},
		"too many wrong passwords":     {setup: func(s *standin) { s.banned = true }, want: core.DownloadClientBanned, logins: 1},
		"a gateway with a sign-in":     {setup: func(s *standin) { s.gateway = true }, want: core.DownloadClientAccessDenied},
		"another program":              {setup: func(s *standin) { s.open = true; s.answers["app/version"] = text(http.StatusOK, "<html>") }, want: core.DownloadClientMalformed},
		"settings that are no JSON":    {setup: func(s *standin) { s.answers["app/preferences"] = text(http.StatusOK, "x") }, want: core.DownloadClientMalformed, logins: 1},
		"a failure inside":             {setup: func(s *standin) { s.answers["torrents/categories"] = text(http.StatusInternalServerError, "") }, want: core.DownloadClientUnavailable, logins: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStandin(t, "5.3.2")
			if test.version != "" {
				s.version = test.version
			}
			if test.setup != nil {
				test.setup(s)
			}
			if test.change == nil {
				test.change = func(*Config) {}
			}
			info, err := s.client(test.change).Test(t.Context(), test.category)
			if got := downloader.ReasonOf(err); got != test.want || (err != nil) != (test.want != "") {
				t.Fatalf("%v, want %q", err, test.want)
			}
			if err == nil && (info.Version != s.version || !slices.Equal(info.Categories, []string{"bloom-tv", "plain"}) || info.Refuses != "") {
				t.Errorf("info %+v", info)
			}
			if failed, ok := errors.AsType[*core.DownloadClientError](err); ok && failed.Delivery != "" {
				t.Errorf("a test has the delivery %q", failed.Delivery)
			}
			if logins := len(s.received("auth/login")); logins != test.logins {
				t.Errorf("%d logins, want %d", logins, test.logins)
			}
		})
	}
}

// Five wrong passwords ban the address of Bloom for an hour, also for a right one. So
// Bloom tries a wrong one once, however often it is asked.
func TestAWrongPasswordIsTriedOnce(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"5.0.0", "5.3.2"} {
		s := newStandin(t, version)
		client := s.client(wrongPassword)
		for range 7 {
			if _, err := client.Jobs(t.Context()); downloader.ReasonOf(err) != core.DownloadClientWrongLogin {
				t.Fatalf("%s: %v", version, err)
			}
		}
		if logins := len(s.received("auth/login")); logins != 1 {
			t.Errorf("%s: %d logins", version, logins)
		}
	}
}

// A session ends after an hour or with a restart. The next call signs in again, once.
func TestAnEndedSessionIsRenewed(t *testing.T) {
	t.Parallel()
	s := newStandin(t, "5.3.2")
	client := s.client()
	for range 3 {
		if _, err := client.Jobs(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if logins := len(s.received("auth/login")); logins != 1 {
		t.Fatalf("%d logins for one session", logins)
	}
	s.mu.Lock()
	s.session = ""
	s.mu.Unlock()
	if _, err := client.Jobs(t.Context()); err != nil || len(s.received("auth/login")) != 2 {
		t.Fatalf("%v, %d logins", err, len(s.received("auth/login")))
	}
	s.answers["torrents/info"] = text(http.StatusForbidden, "Forbidden")
	if _, err := client.Jobs(t.Context()); downloader.ReasonOf(err) != core.DownloadClientAccessDenied || len(s.received("auth/login")) != 3 {
		t.Errorf("a refusal with a new session: %v, %d logins", err, len(s.received("auth/login")))
	}
}

// The password is changed at qBittorrent while the page and a send ask at the same time. Each
// of them gets an error of its own.
func TestAWrongPasswordIsToldToEachCaller(t *testing.T) {
	t.Parallel()
	client := newStandin(t, "5.3.2").client(wrongPassword)
	var callers sync.WaitGroup
	for range 4 {
		callers.Go(func() {
			if _, err := client.Jobs(t.Context()); downloader.ReasonOf(err) != core.DownloadClientWrongLogin {
				t.Errorf("jobs: %v", err)
			}
		})
	}
	callers.Wait()
	_, sent := client.signedIn(t.Context(), "add", nil)
	if _, err := client.Jobs(t.Context()); err == nil {
		t.Error("the jobs of a wrong password")
	}
	if failed, ok := errors.AsType[*core.DownloadClientError](sent); !ok || failed.Operation != "add" || failed.Delivery != core.DownloadNotSent {
		t.Errorf("the error of the send became %v", sent)
	}
}

// The operator lets the own network in without a login, and later not any more.
func TestTheLoginIsSwitchedOnAgain(t *testing.T) {
	t.Parallel()
	s := newStandin(t, "5.3.2")
	s.open = true
	client := s.client()
	if _, err := client.Jobs(t.Context()); err != nil || len(s.received("auth/login")) != 0 {
		t.Fatalf("%v, %d logins", err, len(s.received("auth/login")))
	}
	s.mu.Lock()
	s.open = false
	s.mu.Unlock()
	if _, err := client.Jobs(t.Context()); err != nil || len(s.received("auth/login")) != 1 {
		t.Errorf("%v, %d logins", err, len(s.received("auth/login")))
	}
}

func TestMergingIsReported(t *testing.T) {
	t.Parallel()
	s := newStandin(t, "5.3.2")
	s.answers["app/preferences"] = text(http.StatusOK, `{"merge_trackers":true,"save_path":"/downloads"}`)
	info, err := s.client().Test(t.Context(), "bloom-tv")
	if err != nil || info.Refuses != core.DownloadClientMergesTrackers {
		t.Errorf("%+v, %v", info, err)
	}
}

// DL-16: no credential is in an address, an error, a trace, or a job.
func TestDL16NoCredentialLeaks(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })
	parts := make([]string, 0, 64)
	sent := map[string]bool{}
	for secret, change := range map[string]func(*Config){testPassword: func(*Config) {}, testKey: withKey(testKey)} {
		s := newStandin(t, "5.3.2")
		s.torrents = []map[string]any{record(map[string]any{"name": "x " + secret, "error": secret, "category": secret, "content_path": "/" + secret})}
		client := s.client(change)
		info, testErr := client.Test(t.Context(), "")
		jobs, jobsErr := client.Jobs(t.Context())
		if err := errors.Join(testErr, jobsErr); err != nil || len(jobs.Jobs) != 1 {
			t.Fatalf("%+v, %v", jobs, err)
		}
		s.server.Close()
		_, downErr := client.Jobs(t.Context())
		shown, err := json.Marshal([]any{info, jobs})
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, string(shown), fmt.Sprintf("%+v %#v %v %+v %#v", jobs, jobs, downErr, downErr, downErr))
		for _, call := range s.received("") {
			parts = append(parts, call.uri)
			sent[secret] = sent[secret] || strings.Contains(call.auth, secret) || call.values.Get("password") == secret
		}
	}
	parts = append(parts, fmt.Sprintf("%+v", exporter.GetSpans()))
	seen := strings.Join(parts, "\n")
	if strings.Contains(seen, testPassword) || strings.Contains(seen, testKey) || strings.Contains(seen, "s/+=") {
		t.Errorf("a credential is in %s", seen)
	}
	if !sent[testPassword] || !sent[testKey] || !strings.Contains(seen, "qbt.test") {
		t.Error("control: a credential never arrived, or nothing was recorded")
	}
}
