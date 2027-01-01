package sabnzbd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/BonzTM/bloom/internal/core"
)

// DL-3: right data, and a reason of its own for each kind of wrong data.
func TestDL3EachWrongSettingHasItsReason(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		key, category string
		setup         func(*standin)
		want          core.DownloadClientReason
	}{
		"right":                   {key: testKey, category: "bloom-tv"},
		"a category in capitals":  {key: testKey, category: "Bloom-TV"},
		"no category":             {key: testKey},
		"a wrong key":             {key: "wrong", category: "bloom-tv", want: core.DownloadClientWrongKey},
		"no key":                  {category: "bloom-tv", want: core.DownloadClientWrongKey},
		"the NZB key":             {key: nzbKey, category: "bloom-tv", want: core.DownloadClientAddOnlyKey},
		"an unknown category":     {key: testKey, category: "films", want: core.DownloadClientUnknownCategory},
		"4.1.0":                   {key: testKey, category: "bloom-tv", want: core.DownloadClientOldVersion, setup: version("4.1.0")},
		"4.0.0 with a wrong key":  {key: "wrong", want: core.DownloadClientOldVersion, setup: version("4.0.0")},
		"a test version of 4.2.0": {key: testKey, want: core.DownloadClientOldVersion, setup: version("4.2.0RC1")},
		"4.2.0":                   {key: testKey, setup: version("4.2.0")},
		"10.0.0":                  {key: testKey, setup: version("10.0.0")},
		"a development version":   {key: testKey, setup: version("5.3.0-dev")},
		"no number":               {key: testKey, want: core.DownloadClientMalformed, setup: version("develop")},
		"another program":         {key: testKey, want: core.DownloadClientMalformed, setup: func(s *standin) { s.answers["version"] = says("<html>") }},
		"a host name it does not know": {key: testKey, want: core.DownloadClientHostRefused, setup: func(s *standin) {
			s.answers["version"] = answers(http.StatusForbidden, "Access denied - Hostname verification failed: https://sabnzbd.org/hostname-check")
		}},
		"a network it does not allow": {key: testKey, want: core.DownloadClientAccessDenied, setup: func(s *standin) { s.answers["version"] = answers(http.StatusForbidden, "Access denied") }},
		"a sign-on page before it": {key: testKey, want: core.DownloadClientMalformed, setup: func(s *standin) {
			s.answers["version"] = func(w http.ResponseWriter, _ request) {
				w.Header().Set("Location", "http://login.test/")
				w.WriteHeader(http.StatusFound)
			}
		}},
		"a failure inside": {key: testKey, want: core.DownloadClientUnavailable, setup: func(s *standin) { s.answers["get_cats"] = answers(http.StatusInternalServerError, "") }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStandin(t)
			if test.setup != nil {
				test.setup(s)
			}
			info, err := s.client(test.key).Test(t.Context(), test.category)
			if got := reasonOf(t, err); got != test.want {
				t.Fatalf("reason %q, want %q", got, test.want)
			}
			if err == nil && (info.Version == "" || !slices.Equal(info.Categories, []string{"*", "bloom-tv"})) {
				t.Errorf("info %+v", info)
			}
			if failed, ok := errors.AsType[*core.DownloadClientError](err); ok && failed.Delivery != "" {
				t.Errorf("a test has the delivery %q", failed.Delivery)
			}
			for _, call := range s.received("") {
				if call.file != "" {
					t.Error("the test sent a file")
				}
			}
			if test.want == core.DownloadClientOldVersion && (len(s.received("")) != 1 || !strings.Contains(err.Error(), "deletes the whole folder")) {
				t.Errorf("%d calls, and the operator reads %q", len(s.received("")), err)
			}
		})
	}
}

func version(number string) func(*standin) {
	return func(s *standin) { s.answers["version"] = says(`{"version":"` + number + `"}`) }
}

func TestRecordedConnection(t *testing.T) {
	t.Parallel()
	for _, recordedVersion := range []string{"4.2.0", "5.2.1"} {
		s := newStandin(t)
		s.answers["version"], s.answers["get_cats"] = recorded(t, recordedVersion, "version"), recorded(t, recordedVersion, "categories")
		info, err := s.client(testKey).Test(t.Context(), "bloom-tv")
		if err != nil || info.Version != recordedVersion {
			t.Errorf("%s: %+v, %v", recordedVersion, info, err)
		}
	}
}

// DL-16: the key is in the body of the calls that need it, and nowhere else.
func TestDL16TheKeyIsNowhereElse(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })
	s := newStandin(t)
	s.answers["addfile"] = says(`{"status":true,"nzo_ids":["id"]}`)
	s.answers["history"] = says(list(t, "history", nil, slot(map[string]any{
		"status": "Failed", "fail_message": "cannot fetch http://sab.test/api?apikey=" + testKey, "category": testKey, "storage": "/" + testKey,
		"path": "/" + testKey,
	})))
	client := s.client(testKey)
	info, testErr := client.Test(t.Context(), "bloom-tv")
	jobs, jobsErr := client.Jobs(t.Context())
	id, addErr := client.Add(t.Context(), core.DownloadAddition{Name: "Film", Mark: mark("a"), File: []byte("<nzb/>")})
	if err := errors.Join(testErr, jobsErr, addErr); err != nil || len(jobs.Jobs) != 1 {
		t.Fatalf("%d jobs, %v", len(jobs.Jobs), err)
	}
	_, nameErr := client.Add(t.Context(), core.DownloadAddition{Name: "Film " + testKey, Mark: mark("a"), File: []byte("<nzb/>")})
	if !errors.Is(nameErr, core.ErrInvalidArgument) {
		t.Errorf("a name with the key: %v", nameErr)
	}
	s.server.Close()
	_, downErr := client.Jobs(t.Context())
	text, err := json.Marshal([]any{info, jobs, id})
	if err != nil {
		t.Fatal(err)
	}
	parts := make([]string, 0, 32)
	parts = append(parts, fmt.Sprintf("%s %+v %#v %v %+v %#v %v %+v", text, jobs, jobs, downErr, downErr, downErr, nameErr, exporter.GetSpans()))
	withKey := 0
	for _, call := range s.received("") {
		parts = append(parts, call.uri, fmt.Sprint(call.header))
		if call.values["apikey"] == testKey {
			withKey++
		}
		if call.values["mode"] == "version" && call.values["apikey"] != "" {
			t.Error("the key went out before the version was known")
		}
	}
	seen := strings.Join(parts, "\n")
	if strings.Contains(seen, testKey) {
		t.Errorf("the key is in %s", seen)
	}
	if withKey == 0 || !strings.Contains(seen, "sab.test") || reasonOf(t, downErr) != core.DownloadClientUnreachable {
		t.Errorf("control: %d calls with the key, %v", withKey, downErr)
	}
}

func TestNewRefusesAnAddress(t *testing.T) {
	t.Parallel()
	for _, wrong := range []string{"", "sab.test", "ftp://sab.test", "http://127.0.0.1:8080", "http://169.254.169.254"} {
		if _, err := New(Config{Address: wrong}); err == nil {
			t.Errorf("%q is accepted", wrong)
		}
	}
	for given, want := range map[string]string{"http://sab.test/": "/api", "http://sab.test/sabnzbd": "/sabnzbd/api", "http://sab.test/api": "/api"} {
		s := newStandin(t)
		client, err := New(Config{Address: given, APIKey: core.NewSecretText(testKey), Resolver: s, Dialer: s})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = client.Jobs(t.Context()); err != nil || s.received("")[0].uri != want {
			t.Errorf("%s calls %s, %v", given, s.received("")[0].uri, err)
		}
	}
}

func TestACanceledCallEnds(t *testing.T) {
	t.Parallel()
	s := newStandin(t)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	wait := make(chan struct{})
	t.Cleanup(func() { close(wait) })
	s.answers["queue"] = func(http.ResponseWriter, request) { <-wait }
	_, err := s.client(testKey).Jobs(ctx)
	if reasonOf(t, err) != core.DownloadClientTimeout || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v", err)
	}
}
