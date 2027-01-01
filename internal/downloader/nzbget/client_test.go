package nzbget

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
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
		password string
		method   string
		answer   http.HandlerFunc
		category string
		version  string
		want     core.DownloadClientReason
	}{
		"right":                    {category: "bloom-tv"},
		"no category":              {},
		"16.4":                     {method: "version", answer: recorded(t, "16.4-version"), version: "16.4"},
		"three numbers":            {method: "version", answer: result(`"24.0.1"`), version: "24.0.1"},
		"a test version":           {method: "version", answer: result(`"27.0-testing-20261231"`), version: "27.0"},
		"a wrong password":         {password: "wrong", want: core.DownloadClientWrongLogin},
		"the user that only adds":  {method: "config", answer: refuses("401", "Access denied"), version: "26.3", want: core.DownloadClientAddOnlyKey},
		"15.0":                     {method: "version", answer: result(`"15.0"`), version: "15.0", want: core.DownloadClientOldVersion},
		"an unknown category":      {category: "films", version: "26.3", want: core.DownloadClientUnknownCategory},
		"a gateway with a sign-in": {method: "version", answer: answer(http.StatusUnauthorized, "", "WWW-Authenticate", `Basic realm="home"`), want: core.DownloadClientAccessDenied},
		"another program":          {method: "version", answer: answer(http.StatusOK, "<html>"), want: core.DownloadClientMalformed},
		"a wrong address":          {method: "version", answer: answer(http.StatusNotFound, "Not Found"), want: core.DownloadClientMalformed},
		"it is down":               {method: "version", answer: answer(http.StatusBadGateway, ""), want: core.DownloadClientUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStandin(t)
			if test.answer != nil {
				s.answers[test.method] = test.answer
			}
			client := s.client()
			if test.password != "" {
				client = s.clientWith(test.password)
			}
			info, err := client.Test(t.Context(), test.category)
			if got := downloader.ReasonOf(err); got != test.want || (err != nil) != (test.want != "") {
				t.Fatalf("%v, want %q", err, test.want)
			}
			if err == nil && !slices.Equal(info.Categories, []string{"bloom-tv", "plain"}) || test.version != "" && info.Version != test.version {
				t.Errorf("info %+v", info)
			}
			if failed, ok := errors.AsType[*core.DownloadClientError](err); ok && failed.Delivery != "" {
				t.Errorf("a test has the delivery %q", failed.Delivery)
			}
		})
	}
}

// NZBGet gives each character above U+FFFF as a dot, so Bloom can neither see nor name a
// category with an emoji. Its unknown name would put the files into another folder.
func TestACategoryWithAnEmojiNeedsAnotherName(t *testing.T) {
	t.Parallel()
	s := newStandin(t)
	_, testErr := s.client().Test(t.Context(), "TV🎬")
	one := addition()
	one.Category = "TV🎬"
	_, addErr := s.client().Add(t.Context(), one)
	for operation, err := range map[string]error{"test": testErr, "add": addErr} {
		failed, ok := errors.AsType[*core.DownloadClientError](err)
		if !ok || failed.Reason != core.DownloadClientUnknownCategory || !strings.Contains(failed.Detail, "needs another name") {
			t.Errorf("%s: %v", operation, err)
		}
	}
	if len(s.received("append")) != 0 {
		t.Error("something was sent")
	}
	if _, err := s.client().Test(t.Context(), "日本"); downloader.ReasonOf(err) != core.DownloadClientUnknownCategory || strings.Contains(err.Error(), "another name") {
		t.Errorf("control, a name that NZBGet can pass on: %v", err)
	}
}

func TestRecordedCategories(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"16.4", "26.3"} {
		s := newStandin(t)
		s.answers["config"] = recorded(t, version+"-config")
		if info, err := s.client().Test(t.Context(), "bloom-tv"); err != nil || !slices.Equal(info.Categories, []string{"bloom-tv", "plain"}) {
			t.Errorf("%s: %+v, %v", version, info, err)
		}
	}
}

// DL-16: no credential is in an address, an error, a trace, or a job.
func TestDL16NoCredentialLeaks(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })
	s := newStandin(t)
	s.answers["history"] = result(record(t, map[string]any{"NZBName": testPassword + " [" + string(mark("a")) + "]", "Category": testPassword, "DestDir": "/" + testPassword}))
	client := s.client()
	info, testErr := client.Test(t.Context(), "")
	jobs, jobsErr := client.Jobs(t.Context())
	if err := errors.Join(testErr, jobsErr); err != nil || len(jobs.Jobs) != 1 {
		t.Fatalf("%+v, %v", jobs, err)
	}
	s.answers["config"] = refuses("2", testPassword)
	_, refused := client.Test(t.Context(), "")
	s.server.Close()
	_, down := client.Jobs(t.Context())
	shown, err := json.Marshal([]any{info, jobs})
	if err != nil {
		t.Fatal(err)
	}
	login := base64.StdEncoding.EncodeToString([]byte("bloom:" + testPassword))
	calls := s.received("")
	parts := make([]string, 0, len(calls)+3)
	parts = append(parts, string(shown), fmt.Sprintf("%+v %#v %v %+v %#v %+v %#v", jobs, jobs, down, down, down, refused, refused), fmt.Sprintf("%+v", exporter.GetSpans()))
	sent := false
	for _, call := range calls {
		parts = append(parts, call.uri)
		sent = sent || strings.Contains(call.auth, login)
	}
	seen := strings.Join(parts, "\n")
	if strings.Contains(seen, testPassword) || strings.Contains(seen, login) {
		t.Errorf("a credential is in %s", seen)
	}
	if !sent || !strings.Contains(seen, "nzbget.test") {
		t.Error("control: the login never arrived, or nothing was recorded")
	}
}

func TestAUserWithAColonIsRefused(t *testing.T) {
	t.Parallel()
	if _, err := New(Config{Address: "http://nzbget.test", Username: "a:b"}); !errors.Is(err, core.ErrInvalidArgument) {
		t.Error(err)
	}
}
