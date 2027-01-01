package backup

import (
	"bytes"
	"context"
	"io"
)

// outputBuffer is how much one write to the output has.
const outputBuffer = 64 << 10

// interruptible ends a write when its context ends, also when nobody reads the other
// end of a pipe. The write itself can then go on with its own copy of the data.
type interruptible struct {
	ctx context.Context //nolint:containedctx // An io.Writer has no other way to get it.
	out io.Writer
}

func (w interruptible) Write(data []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	type result struct {
		written int
		err     error
	}
	own := bytes.Clone(data)
	done := make(chan result, 1)
	go func() {
		written, err := w.out.Write(own)
		done <- result{written, err}
	}()
	select {
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	case end := <-done:
		return end.written, end.err
	}
}
