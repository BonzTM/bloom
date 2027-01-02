package outbound

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/BonzTM/bloom/internal/core"
)

func send(body string) Post {
	return Post{URL: "http://client.test/api", ContentType: "text/plain", Body: []byte(body), MaxBytes: limit}
}

// failedPost returns the reason, and whether the service can have got the call.
func failedPost(t *testing.T, err error) (Reason, bool) {
	t.Helper()
	failed, ok := errors.AsType[*Error](err)
	if !ok {
		t.Fatalf("error %T is not an *Error: %v", err, err)
	}
	return failed.Reason, failed.Arrived
}

// A body goes to a private origin, and only its answer comes back.
func TestPostSendsTheBodyOnce(t *testing.T) {
	t.Parallel()
	n := newNetwork()
	n.name("client.test", "10.0.0.5")
	var got string
	origin := n.serve(t, "10.0.0.5:80", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		got = fmt.Sprint(r.Method, " ", r.ContentLength, " ", r.Header.Get("Content-Type"), " ", string(body))
		answer("done")(w, r)
	})
	response, err := n.client(t, Policy{Address: "http://client.test"}).Post(t.Context(), send("a file"))
	if err != nil || response.Status != http.StatusOK || string(response.Body) != "done" || response.Address.Reveal() != "http://client.test/api" {
		t.Fatalf("answer %d %q, %v", response.Status, response.Body, err)
	}
	if got != "POST 6 text/plain a file" || len(origin.received()) != 1 {
		t.Errorf("the service got %q in %d calls", got, len(origin.received()))
	}
}

// A download client gets its key or its cookie in a header. The headers of the caller stay
// as they are, because a session uses them for the next call too.
func TestPostSendsTheHeaders(t *testing.T) {
	t.Parallel()
	n := newNetwork()
	n.name("client.test", "10.0.0.5")
	var got string
	n.serve(t, "10.0.0.5:80", func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Cookie") + " " + r.Header.Get("Content-Type")
		answer("done")(w, r)
	})
	post := send("a file")
	post.Header = http.Header{"Cookie": {"SID=1"}}
	if _, err := n.client(t, Policy{Address: "http://client.test"}).Post(t.Context(), post); err != nil {
		t.Fatal(err)
	}
	if got != "SID=1 text/plain" || len(post.Header) != 1 {
		t.Errorf("the service got %q, and the caller has %v", got, post.Header)
	}
}

// IX-10 for an upload: it has the credential in its body, so no other host gets it, not
// even one that the operator allowed for a Get.
func TestPostGoesToTheOriginOnly(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		url, location string
		want          Reason
		arrived       bool
	}{
		"another port":                   {url: "http://client.test:81/api", want: RefusedPort},
		"another host":                   {url: "http://new.test/api", want: RefusedHost},
		"an allowed host":                {url: "http://files.test/api", want: RefusedHost},
		"HTTPS on the same host":         {url: "https://client.test/api", want: RefusedUseHTTPS},
		"a redirect to an allowed host":  {url: "http://client.test/api", location: "http://files.test/api", want: RefusedRedirects, arrived: true},
		"a redirect on the same host":    {url: "http://client.test/api", location: "/login", want: RefusedRedirects, arrived: true},
		"no address":                     {url: "http://%zz", want: RefusedAddress},
		"a redirect of a policy with it": {url: "http://client.test/api", location: "http://client.test/other", want: RefusedRedirects, arrived: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newNetwork()
			n.name("client.test", "10.0.0.5")
			n.name("files.test", "203.0.113.5")
			n.name("new.test", "203.0.113.6")
			origin := n.serve(t, "10.0.0.5:80", redirect(test.location))
			files := n.serve(t, "203.0.113.5:80", answer("trap"))
			client := n.client(t, Policy{Address: "http://client.test", Hosts: []string{"files.test"}, Redirects: 5})
			post := send(testKey)
			post.URL = test.url
			_, err := client.Post(t.Context(), post)
			if reason, arrived := failedPost(t, err); reason != test.want || arrived != test.arrived {
				t.Errorf("%s, arrived %t; want %s, %t", reason, arrived, test.want, test.arrived)
			}
			if calls := len(origin.received()); len(files.received()) != 0 || calls > 1 || (calls == 1) != test.arrived {
				t.Errorf("%d calls at the origin and %d elsewhere", calls, len(files.received()))
			}
		})
	}
}

// NZBGet takes the file of a release as base64, inside other parameters.
func TestTheLargestFileFitsInABody(t *testing.T) {
	t.Parallel()
	if need := base64.StdEncoding.EncodedLen(MaxFileBytes) + 1<<20; need > maxBodyBytes {
		t.Errorf("a file needs %d bytes, and a body can have %d", need, maxBodyBytes)
	}
}

// Only a call that the service never saw can be made again without a question.
func TestPostSaysWhetherTheCallCanHaveArrived(t *testing.T) {
	t.Parallel()
	hang := func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	for name, test := range map[string]struct {
		handler http.HandlerFunc
		address string
		post    Post
		want    Reason
		arrived bool
	}{
		"nothing listens":            {address: "http://down.test", post: Post{URL: "http://down.test/api"}, want: FailedUnreachable},
		"a name that does not exist": {address: "http://none.test", post: Post{URL: "http://none.test/api"}, want: FailedUnreachable},
		"a body that is too large":   {address: "http://client.test", post: Post{URL: "/api", Body: make([]byte, maxBodyBytes+1)}, want: RefusedBody},
		"no answer in time":          {handler: hang, address: "http://client.test", post: Post{URL: "/api"}, want: FailedTimeout, arrived: true},
		"the connection breaks": {
			handler: func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
			address: "http://client.test", post: Post{URL: "/api"}, want: FailedUnreachable, arrived: true,
		},
		"an answer that is too large": {handler: answer("four"), address: "http://client.test", post: Post{URL: "/api", MaxBytes: 3}, want: FailedTooLarge, arrived: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newNetwork()
			n.name("client.test", "10.0.0.5")
			n.name("down.test", "10.0.0.9")
			var origin *site
			if test.handler != nil {
				origin = n.serve(t, "10.0.0.5:80", test.handler)
			}
			limit := time.Minute
			if test.want == FailedTimeout {
				limit = time.Second // Time for the call to arrive, also on a slow computer.
			}
			_, err := n.client(t, Policy{Address: test.address, Timeout: limit}).Post(t.Context(), test.post)
			if reason, arrived := failedPost(t, err); reason != test.want || arrived != test.arrived {
				t.Errorf("%s, arrived %t; want %s, %t", reason, arrived, test.want, test.arrived)
			}
			if origin != nil && len(origin.received()) != 1 {
				t.Errorf("%d calls, want one: a call is never repeated", len(origin.received()))
			}
		})
	}
}

// A handshake that fails ends before the first byte of the call.
func TestPostBeforeAHandshakeHasNotArrived(t *testing.T) {
	t.Parallel()
	n := newNetwork()
	n.name("client.test", "10.0.0.5")
	origin := n.serveTLS(t, "10.0.0.5:443", answer("done"))
	client, err := New(Policy{Address: "https://client.test", Resolver: n, Dialer: n}) // It does not know the certificate.
	if err != nil {
		t.Fatal(err)
	}
	post := send("a file")
	post.URL = "https://client.test/api"
	_, err = client.Post(t.Context(), post)
	if reason, arrived := failedPost(t, err); reason != FailedCertificate || arrived || len(origin.received()) != 0 {
		t.Errorf("%s, arrived %t, %d calls", reason, arrived, len(origin.received()))
	}
}

type countingDialer struct {
	*network
	dials atomic.Int64
}

func (d *countingDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	d.dials.Add(1)
	return d.network.DialContext(ctx, network, address)
}

// IX-11 for an upload: the credential of its body is in no error and no span.
func TestIX11PostKeepsItsBodyOut(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })
	n := &countingDialer{network: newNetwork()}
	n.name("client.test", "10.0.0.5")
	n.serve(t, "10.0.0.5:80", answer("done"))
	client, err := New(Policy{Address: "http://client.test", Secrets: []core.SecretText{core.NewSecretText(leakKey)}, Resolver: n, Dialer: n})
	if err != nil {
		t.Fatal(err)
	}
	seen := make([]string, 0, 3)
	for _, maxBytes := range []int64{limit, 1} {
		post := send("apikey=" + leakKey)
		post.MaxBytes = maxBytes
		_, err := client.Post(t.Context(), post)
		seen = append(seen, fmt.Sprintf("%v %+v %#v", err, err, err))
	}
	spans := exporter.GetSpans()
	seen = append(seen, fmt.Sprintf("%+v", spans))
	if strings.Contains(strings.Join(seen, "\n"), leakKey) {
		t.Error("the credential is in an error or a span")
	}
	if len(spans) != 2 || spans[0].Name != "outbound POST" || !slices.Contains(seen, "<nil> <nil> <nil>") || n.dials.Load() != 2 {
		t.Errorf("control: %d spans, %d connections, %q", len(spans), n.dials.Load(), seen[:2])
	}
}
