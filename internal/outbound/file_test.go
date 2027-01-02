package outbound

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// fetchFile gets one file as the clients of the sites do.
func fetchFile(t *testing.T, handler http.HandlerFunc) ([]byte, error) {
	t.Helper()
	n := newNetwork()
	n.name("site.test", "93.184.216.34")
	n.serve(t, "93.184.216.34:80", handler)
	client := n.client(t, Policy{Address: "http://site.test", Resolver: n, Dialer: n})
	response, err := client.Get(t.Context(), Request{URL: "http://site.test/f", MaxBytes: MaxFileBytes, Receive: ReceiveFile, Uncompressed: true})
	return response.Body, err
}

// sendAll stops when the client has left.
func sendAll(w io.Writer, data []byte) {
	if _, err := w.Write(data); err != nil {
		panic(http.ErrAbortHandler)
	}
}

// withoutLength sends the headers before the body, so they have no length.
func withoutLength(w http.ResponseWriter) {
	if err := http.NewResponseController(w).Flush(); err != nil {
		panic(http.ErrAbortHandler)
	}
}

// Sites give the length of a file or not, and many compress it.
func TestReceiveFile(t *testing.T) {
	t.Parallel()
	for name, size := range map[string]int{"none": 0, "an nzb": 300_000, "as large as a small one can be": largeFileBytes, "a large nzb": 20_000_000, "the largest one": MaxFileBytes} {
		file := bytes.Repeat([]byte("0123456789"), size/10+1)[:size]
		for way, handler := range map[string]http.HandlerFunc{
			"compressed when that is fine": func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Accept-Encoding") != "identity" {
					t.Errorf("the site was asked for %q", r.Header.Get("Accept-Encoding"))
				}
				w.Header().Set("Content-Length", strconv.Itoa(size))
				sendAll(w, file)
			},
			"with its length": func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(size))
				sendAll(w, file)
			},
			"without": func(w http.ResponseWriter, _ *http.Request) { withoutLength(w); sendAll(w, file) },
			"compressed in any case": func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Encoding", "gzip")
				zipped := gzip.NewWriter(w)
				sendAll(zipped, file)
				if err := zipped.Close(); err != nil {
					panic(http.ErrAbortHandler)
				}
			},
		} {
			got, err := fetchFile(t, handler)
			if err != nil || !bytes.Equal(got, file) {
				t.Errorf("%s %s: %d bytes, %v, want %d", name, way, len(got), err, size)
			}
			if room := cap(got); way == "with its length" && room != size || room > size+size/4+64 {
				t.Errorf("%s %s: the buffer has room for %d, want %d", name, way, room, size)
			}
		}
	}
}

func TestReceiveFileRefuses(t *testing.T) {
	t.Parallel()
	part := bytes.Repeat([]byte("x"), 5<<20)
	endless := func(w http.ResponseWriter) {
		for range MaxFileBytes/len(part) + 1 {
			if _, err := w.Write(part); err != nil {
				return
			}
		}
	}
	for name, test := range map[string]struct {
		handler http.HandlerFunc
		want    Reason
	}{
		"a length over the limit": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(MaxFileBytes+1))
			sendAll(w, part)
		}, FailedTooLarge},
		"one byte over the limit without a length": {func(w http.ResponseWriter, _ *http.Request) {
			withoutLength(w)
			if _, err := w.Write(make([]byte, MaxFileBytes+1)); err != nil {
				return // The client can leave before the end.
			}
		}, FailedTooLarge},
		"more than the limit without a length": {func(w http.ResponseWriter, _ *http.Request) { withoutLength(w); endless(w) }, FailedTooLarge},
		"a connection that breaks": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(2*len(part)))
			sendAll(w, part)
			panic(http.ErrAbortHandler)
		}, FailedUnreachable},
		"a connection that breaks without a length": {func(w http.ResponseWriter, _ *http.Request) {
			withoutLength(w)
			sendAll(w, part)
			panic(http.ErrAbortHandler)
		}, FailedUnreachable},
	} {
		got, err := fetchFile(t, test.handler)
		if failed, ok := errors.AsType[*Error](err); !ok || failed.Reason != test.want || got != nil {
			t.Errorf("%s: %d bytes, %v, want %s", name, len(got), err, test.want)
		}
	}
}

// slowFile sends its bytes at once, and ends after a while.
type slowFile struct {
	left int
	wait time.Duration
}

func (f *slowFile) Read(buffer []byte) (int, error) {
	if f.left == 0 {
		time.Sleep(f.wait)
		return 0, io.EOF
	}
	count := min(f.left, len(buffer))
	f.left -= count
	return count, nil
}

// Three downloads at once must not need the room of three large files.
func TestLargeFilesComeOneAfterTheOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files, began := newFileReader(), time.Now()
		var group sync.WaitGroup
		read := func(size int, want time.Duration) {
			group.Go(func() {
				if _, err := files.receive(t.Context(), sizedBody{&slowFile{size, 10 * time.Second}, -1}); err != nil || time.Since(began) != want {
					t.Errorf("a file of %d bytes came after %s, %v, want %s", size, time.Since(began), err, want)
				}
			})
			synctest.Wait()
		}
		read(2*largeFileBytes, 10*time.Second)
		read(2*largeFileBytes, 20*time.Second)
		read(1000, 10*time.Second)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if _, err := files.receive(ctx, sizedBody{&slowFile{left: 2 * largeFileBytes}, 2 * largeFileBytes}); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a download that waits too long: %v", err)
		}
		group.Wait()
	})
}
