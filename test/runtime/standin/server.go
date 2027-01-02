// Package standin has small copies of the outside services that Bloom talks to.
// Each one keeps its state in memory and records every call, so that a check can
// read what Bloom did without asking Bloom.
package standin

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// maxBody is what a stand-in takes, and keptBody what it keeps of each call.
const (
	maxBody  = 128 << 20
	keptBody = 1 << 20
)

// Call is one request that Bloom sent. It has no headers, because they carry keys.
type Call struct {
	At     time.Time `json:"at"`
	Ended  time.Time `json:"ended,omitzero"` // When the answer was written or the connection closed, or zero before that.
	Method string    `json:"method"`
	Path   string    `json:"path"`
	Query  string    `json:"query,omitempty"`
	Body   string    `json:"body,omitempty"`
	Status int       `json:"status"`
}

// Server is the part that every stand-in shares: one address and the call record.
type Server struct {
	URL string

	http     *http.Server
	listener net.Listener
	handler  http.Handler
	mu       sync.Mutex
	calls    []Call
	open     map[net.Conn][]int // The calls of each connection whose answer is not written yet.
	hanging  bool
	held     *heldPort // While the server is down.
}

// CheckAddress refuses what Bloom or the network must not see: Bloom rejects
// loopback, and a stand-in on all interfaces is open to other machines.
func CheckAddress(host string) error {
	address, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("stand-in address: %w", err)
	}
	if !address.IsPrivate() {
		return fmt.Errorf("stand-in address %s is not a private address of this machine", host)
	}
	return nil
}

// serve starts a stand-in on a free port. Only one with a certificate speaks HTTPS.
func serve(ctx context.Context, host string, handler http.Handler, certificates ...tls.Certificate) (*Server, error) {
	if err := CheckAddress(host); err != nil {
		return nil, err
	}
	return listen(ctx, host, handler, certificates...)
}

func listen(ctx context.Context, host string, handler http.Handler, certificates ...tls.Certificate) (*Server, error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		return nil, fmt.Errorf("stand-in: %w", err)
	}
	s := &Server{URL: "http://" + listener.Addr().String(), listener: listener, open: map[net.Conn][]int{}}
	s.handler = s.record(handler)
	s.http = s.newHTTP()
	start := s.http.Serve
	if len(certificates) > 0 {
		s.URL = "https://" + listener.Addr().String()
		s.http.TLSConfig = &tls.Config{Certificates: certificates, MinVersion: tls.VersionTLS12}
		start = func(listener net.Listener) error { return s.http.ServeTLS(listener, "", "") }
	}
	go func() {
		if err := start(listener); !errors.Is(err, http.ErrServerClosed) {
			panic(err) // The listener is ours, so nothing else can end it.
		}
	}()
	return s, nil
}

// connectionKey finds the connection of a request in its context.
type connectionKey struct{}

// newHTTP also notes when an answer has left. The end of a handler is too early for that: a
// short answer is written only afterwards. A flush there would take its Content-Length away.
func (s *Server) newHTTP() *http.Server {
	return &http.Server{
		Handler: s.handler, ReadHeaderTimeout: 5 * time.Second,
		ConnContext: func(ctx context.Context, connection net.Conn) context.Context {
			return context.WithValue(ctx, connectionKey{}, connection)
		},
		ConnState: s.noteEnd,
	}
}

// noteEnd ends the calls of a connection that has nothing more to write.
func (s *Server) noteEnd(connection net.Conn, state http.ConnState) {
	if state != http.StateIdle && state != http.StateClosed {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, index := range s.open[connection] {
		s.calls[index].Ended = time.Now()
	}
	delete(s.open, connection)
}

// Close stops the stand-in for good and drops its open connections.
func (s *Server) Close() error {
	err := s.http.Close()
	if s.held != nil {
		err = errors.Join(err, s.held.release())
		s.held = nil
	}
	return err
}

// TakeDown drops the open connections and refuses each new one until Resume. It keeps the port,
// because any program of this machine could get a free one meanwhile.
func (s *Server) TakeDown() error {
	if err := s.http.Close(); err != nil {
		return err
	}
	// A server that has only just begun does not know its listener yet, and closes it later.
	err := s.listener.Close()
	if err != nil && !errors.Is(err, net.ErrClosed) {
		return err
	}
	s.held, err = holdPort(strings.TrimPrefix(s.URL, "http://"))
	return err
}

// Hang makes the server take each call and never answer it.
func (s *Server) Hang() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hanging = true
}

// Resume makes a server work again that hangs or is down. It keeps its address. It does
// not work for a server with a certificate.
func (s *Server) Resume() error {
	s.mu.Lock()
	wasHanging := s.hanging
	s.hanging = false
	s.mu.Unlock()
	if wasHanging {
		return nil
	}
	if s.held == nil {
		return errors.New("stand-in: it was not down")
	}
	listener, err := s.held.listen()
	s.held = nil
	if err != nil {
		return fmt.Errorf("stand-in: %w", err)
	}
	server := s.newHTTP()
	s.http, s.listener = server, listener
	go func() {
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			panic(err) // The listener is ours, so nothing else can end it.
		}
	}()
	return nil
}

// Calls returns the recorded calls with this method and path prefix, oldest first.
// An empty method matches each one.
func (s *Server) Calls(method, pathPrefix string) []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	matches := []Call{}
	for _, call := range s.calls {
		if (method == "" || call.Method == method) && strings.HasPrefix(call.Path, pathPrefix) {
			matches = append(matches, call)
		}
	}
	return matches
}

func (s *Server) record(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := readBody(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		// The call counts before its effect shows, so a check that saw the effect finds it.
		s.mu.Lock()
		index := len(s.calls)
		s.calls = append(s.calls, Call{
			At: time.Now(), Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body[:min(len(body), keptBody)]),
		})
		if connection, ok := r.Context().Value(connectionKey{}).(net.Conn); ok {
			s.open[connection] = append(s.open[connection], index)
		}
		hanging := s.hanging
		s.mu.Unlock()
		if hanging {
			<-r.Context().Done()
			return
		}
		answer := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(answer, r)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.calls[index].Status = answer.status
	})
}

// readBody takes the room once when the length is known. To grow by steps costs the most for the
// largest file, and the race detector multiplies that.
func readBody(r *http.Request) ([]byte, error) {
	if r.ContentLength < 0 || r.ContentLength > maxBody {
		return io.ReadAll(io.LimitReader(r.Body, maxBody))
	}
	body := make([]byte, r.ContentLength)
	_, err := io.ReadFull(r.Body, body)
	return body, err
}

// takeFile cuts the file out of a body, between these two texts, and leaves the rest to be read.
// The parsers of the standard library look at each byte, which costs 27 times as much under the
// race detector: with 32 MiB, a busy machine of CI did not answer for 37 seconds.
func takeFile(r *http.Request, before, after string) ([]byte, error) {
	body, err := readBody(r)
	if err != nil {
		return nil, err
	}
	rest := body
	var file []byte
	if start := bytes.Index(body, []byte(before)); start >= 0 {
		start += len(before)
		if length := bytes.Index(body[start:], []byte(after)); length >= 0 {
			file = body[start : start+length]
			rest = slices.Concat(body[:start], body[start+length:])
		}
	}
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(rest)), int64(len(rest))
	return file, nil
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

// Unwrap lets the proxy take over the connection.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
