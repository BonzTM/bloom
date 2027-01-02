package definition

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// siteBody is an answer that is made while somebody reads it, so that it takes no memory
// before. Each site sends other values.
func siteBody(site, rows int) io.Reader {
	row := fmt.Sprintf(`{"id":"%d","attributes":{"name":"%s"}},`, site, strings.Repeat(string(rune('a'+site)), 800))
	return io.MultiReader(strings.NewReader(`{"total":1,"data":[`), io.LimitReader(&repeated{text: row}, int64(rows*len(row))), strings.NewReader(`{}]}`))
}

type repeated struct {
	text string
	at   int
}

func (r *repeated) Read(into []byte) (int, error) {
	count := 0
	for count < len(into) {
		copied := copy(into[count:], r.text[r.at:])
		count, r.at = count+copied, (r.at+copied)%len(r.text)
	}
	return count, nil
}

// SD-6: 14 sites send 9 MB each at the same moment, and the work on each goes up to its own
// limit of output. All of it together stays within 128 MB. Not parallel, because it counts memory.
func TestSD6AnswersWaitOutsideOfMemory(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(10)) // Count what is in use, and not what is left over.
	d, reader := answerDefinition(t, "tracker"), NewReader(quiet)
	reader.short, reader.whole = time.Hour, 2*time.Hour // All of the work, on any computer.
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	ctx, stop := context.WithCancel(t.Context())
	peak := make(chan uint64)
	go func() {
		most := uint64(0)
		for ctx.Err() == nil {
			var now runtime.MemStats
			runtime.ReadMemStats(&now)
			most = max(most, now.HeapAlloc)
			time.Sleep(time.Millisecond)
		}
		peak <- most
	}()
	var sites sync.WaitGroup
	for site := range 14 {
		sites.Go(func() {
			data, done, err := reader.Receive(t.Context(), siteBody(site, 11_000))
			defer done()
			if err != nil || len(data) < 8<<20 {
				t.Errorf("site %d: %d bytes, %v", site, len(data), err)
				return
			}
			if _, err = reader.ReadAnswer(t.Context(), d, d.Search.Paths[0], answerRun(), data); !errors.Is(err, ErrTooMuchOutput) {
				t.Errorf("site %d: %v", site, err)
			}
		})
	}
	sites.Wait()
	stop()
	used := (max(<-peak, before.HeapAlloc) - before.HeapAlloc) >> 20
	t.Logf("14 answers of 9 MB at once use at most %d MB", used)
	if used > 128 {
		t.Errorf("used %d MB", used)
	}
}

// A large answer that arrives slowly does not hold up the small ones of other sites, and a
// second large one waits at its site.
func TestSmallAnswersPassALargeOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := NewReader(quiet)
		large := bytes.Repeat([]byte("x"), 2*smallAnswer)
		slow, send := io.Pipe()
		go func() {
			if _, err := send.Write(large); err != nil {
				t.Error(err)
			}
			time.Sleep(20 * time.Second)
			if err := send.Close(); err != nil {
				t.Error(err)
			}
		}()
		var doneWithFirst func()
		first := make(chan int, 1)
		go func() {
			data, done, err := reader.Receive(t.Context(), slow)
			if err != nil {
				t.Error(err)
			}
			doneWithFirst = done
			first <- len(data)
		}()
		synctest.Wait()
		for range 2 * smallAnswers {
			data, done, err := reader.Receive(t.Context(), strings.NewReader("small"))
			if err != nil || string(data) != "small" {
				t.Fatalf("%q, %v", data, err)
			}
			done()
		}
		// The second one gives up, and takes no place with it.
		short, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, done, err := reader.Receive(short, bytes.NewReader(large))
		done()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a second large one: %v", err)
		}
		if got := <-first; got != len(large) {
			t.Errorf("the first has %d bytes", got)
		}
		doneWithFirst()
		data, done, err := reader.Receive(t.Context(), io.LimitReader(&repeated{text: "y"}, 2*maxAnswerBytes))
		done()
		if err != nil || len(data) != maxAnswerBytes+1 {
			t.Errorf("one that is too large: %d bytes, %v", len(data), err)
		}
		if free := [2]int{reader.room.small.free, reader.room.large.free}; free != [2]int{smallAnswers, largeAnswers} {
			t.Errorf("free places = %v", free)
		}
	})
}
