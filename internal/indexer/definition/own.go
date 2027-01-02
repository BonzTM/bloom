package definition

import (
	"context"
	"errors"
)

// ReadJSON runs work on an answer of a site that has code of its own, within the limits of
// all answers together. It first checks the size of the answer and the number of its parts,
// so work can use the library.
func (r *Reader) ReadJSON(ctx context.Context, data []byte, work func() error) (err error) {
	if len(data) > maxAnswerBytes {
		return ErrTooMuchOutput
	}
	if err = r.turns.take(ctx, false); err != nil {
		return err
	}
	defer r.turns.give()
	limited, cancel := context.WithTimeout(ctx, r.whole)
	defer cancel()
	defer recovered(&err, "the answer cannot be read")
	if _, err = parseJSON(limited, data); err == nil {
		err = work()
	}
	if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return ErrTooSlow
	}
	return err
}
