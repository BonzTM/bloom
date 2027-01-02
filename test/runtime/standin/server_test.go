package standin

import (
	"errors"
	"net"
	"net/http"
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
