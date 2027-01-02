package standin

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"
)

// slowListener gives connections that take their time to write.
type slowListener struct {
	net.Listener

	delay time.Duration
}

type slowConnection struct {
	net.Conn

	delay time.Duration
}

func (l slowListener) Accept() (net.Conn, error) {
	connection, err := l.Listener.Accept()
	return &slowConnection{connection, l.delay}, err
}

func (c *slowConnection) Write(data []byte) (int, error) {
	time.Sleep(c.delay)
	return c.Conn.Write(data)
}

// A check that waited too long must see whether the stand-in was the slow part. A short answer
// is written only after its handler, so the time of that counts too.
func TestCallEndsWhenItsAnswerIsWritten(t *testing.T) {
	const delay = 50 * time.Millisecond
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{open: map[net.Conn][]int{}}
	handled := make(chan time.Time, 2)
	server.handler = server.record(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls := server.Calls("", "/"); !calls[len(calls)-1].Ended.IsZero() {
			t.Errorf("a call has ended before its answer: %+v", calls)
		}
		w.WriteHeader(http.StatusNoContent)
		handled <- time.Now()
	}))
	server.http = server.newHTTP()
	done := make(chan error, 1)
	go func() { done <- server.http.Serve(slowListener{listener, delay}) }()
	for range 2 { // The second one uses the connection of the first.
		request, requestErr := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listener.Addr().String(), nil)
		if requestErr != nil {
			t.Fatal(requestErr)
		}
		answer, requestErr := http.DefaultClient.Do(request)
		if requestErr != nil {
			t.Fatal(requestErr)
		}
		if requestErr = answer.Body.Close(); requestErr != nil {
			t.Error(requestErr)
		}
	}
	if err = server.http.Shutdown(t.Context()); err != nil { // It waits until each answer is written.
		t.Fatal(err)
	}
	if err = <-done; !errors.Is(err, http.ErrServerClosed) {
		t.Error(err)
	}
	calls := server.Calls("", "/")
	if len(calls) != 2 {
		t.Fatalf("%d calls, want 2", len(calls))
	}
	for _, call := range calls {
		if late := call.Ended.Sub(<-handled); late < delay || call.Status != http.StatusNoContent {
			t.Errorf("%+v ended %s after its handler, want %s or more", call, late, delay)
		}
	}
}

// While a server is down, a program that asks for its port must not get it: the server could not
// come back, or the program would answer in its place.
func TestServerKeepsItsPortWhileItIsDown(t *testing.T) {
	t.Parallel()
	server, err := listen(t.Context(), "127.0.0.1", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := server.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	address := strings.TrimPrefix(server.URL, "http://")
	dial := func() (net.Conn, error) { return (&net.Dialer{}).DialContext(t.Context(), "tcp", address) }
	for round := range 3 {
		old, dialErr := dial() // The server drops it, and its end stays in the system for a while.
		if dialErr != nil {
			t.Fatalf("round %d: the server does not answer: %v", round, dialErr)
		}
		if err = server.TakeDown(); err != nil {
			t.Fatal(err)
		}
		if _, err = dial(); !errors.Is(err, syscall.ECONNREFUSED) {
			t.Errorf("round %d: a connection while it is down: %v, want a refusal", round, err)
		}
		for _, wanted := range []string{address, strings.Replace(address, "127.0.0.1", "0.0.0.0", 1)} {
			if taker, takeErr := (&net.ListenConfig{}).Listen(t.Context(), "tcp", wanted); takeErr == nil {
				t.Errorf("round %d: another program got %s: %v", round, wanted, taker.Close())
			}
		}
		if err = errors.Join(server.Resume(), old.Close()); err != nil {
			t.Fatal(err)
		}
	}
	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err = response.Body.Close(); err != nil || response.StatusCode != http.StatusNotFound {
		t.Errorf("after it came back it answers %d, %v", response.StatusCode, err)
	}
	if err = server.Resume(); err == nil {
		t.Error("a server that is not down comes back")
	}
}
