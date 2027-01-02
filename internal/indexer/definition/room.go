package definition

import (
	"bytes"
	"context"
	"io"
	"sync"
)

const (
	// smallAnswer is the room that each answer may use while it arrives and waits. Nearly
	// every one fits.
	smallAnswer = 1 << 20
	// smallAnswers is how many can be in memory at a time, and largeAnswers how many of
	// these can be larger, up to maxAnswerBytes.
	smallAnswers = 20
	largeAnswers = 1
)

// room limits the memory of all answers that arrive, wait, or are read. An answer waits for
// its room before its body is read, so that it waits at the site and not in Bloom.
type room struct{ small, large *turns }

func newRoom() *room { return &room{small: newTurns(smallAnswers), large: newTurns(largeAnswers)} }

// Receive reads the body of an answer into reserved memory. The caller calls done when it
// does not need the answer any more, also after an error. A body that is too large for
// ReadAnswer comes back cut off, one byte longer than allowed.
func (r *Reader) Receive(ctx context.Context, body io.Reader) (data []byte, done func(), err error) {
	if err = r.room.small.take(ctx, false); err != nil {
		return nil, func() {}, err
	}
	done = sync.OnceFunc(r.room.small.give)
	var start bytes.Buffer
	if _, err = io.CopyN(&start, body, smallAnswer); err != nil {
		if err == io.EOF { //nolint:errorlint // CopyN returns it as it is.
			err = nil
		}
		return start.Bytes(), done, err
	}
	// It keeps its small place while it waits for the large one. Nobody with the large one
	// waits for a small one, so this ends.
	if err = r.room.large.take(ctx, false); err != nil {
		return nil, done, err
	}
	done = sync.OnceFunc(func() {
		r.room.large.give()
		r.room.small.give()
	})
	whole := bytes.NewBuffer(make([]byte, 0, maxAnswerBytes+bytes.MinRead+1))
	whole.Write(start.Bytes())
	_, err = io.Copy(whole, io.LimitReader(body, maxAnswerBytes+1-smallAnswer))
	return whole.Bytes(), done, err
}
