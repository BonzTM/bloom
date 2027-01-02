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

// interruptibleReader is the same for the input.
type interruptibleReader struct {
	ctx context.Context //nolint:containedctx // See interruptible.
	in  io.Reader
}

// Interruptible returns an output for a file or a pipe of the operating system, which
// ends every write with ctx. A write can still use out after that, so out must not be
// something that somebody else goes on with, such as the answer to a request.
func Interruptible(ctx context.Context, out io.Writer) io.Writer {
	return interruptible{ctx: ctx, out: out}
}

func (r interruptibleReader) Read(data []byte) (int, error) {
	own := make([]byte, len(data))
	read, err := untilDone(r.ctx, func() (int, error) { return r.in.Read(own) })
	return copy(data, own[:read]), err
}

func (w interruptible) Write(data []byte) (int, error) {
	own := bytes.Clone(data)
	return untilDone(w.ctx, func() (int, error) { return w.out.Write(own) })
}

// untilDone returns when the work or the context ends. The work may use only what
// nobody else uses, because it can go on.
func untilDone(ctx context.Context, work func() (int, error)) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	type result struct {
		count int
		err   error
	}
	done := make(chan result, 1)
	go func() {
		count, err := work()
		done <- result{count, err}
	}()
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case end := <-done:
		return end.count, end.err
	}
}
