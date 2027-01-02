package outbound

import (
	"context"
	"errors"
	"io"
	"slices"
)

const (
	// MaxFileBytes limits the file of a release.
	MaxFileBytes = 100 << 20
	// largeFileBytes is from where on a file needs the one place for large ones. Most files
	// are far below it.
	largeFileBytes = 4 << 20
)

// fileReader lets one large file be read at a time.
type fileReader struct{ large chan struct{} }

func newFileReader() fileReader { return fileReader{make(chan struct{}, 1)} }

// files is the one of this process, because all its calls share the memory.
var files = newFileReader()

// sizedBody also has the length that the other side promised, or -1.
type sizedBody struct {
	io.Reader

	length int64
}

// ReceiveFile reads the file of a release into one buffer of its exact size. A promised
// length above the limit is refused before the first byte. With a length, the room is
// reserved before reading and nothing is copied. Without one, it takes the room twice for a
// moment: the limit as the room would cost far more for the usual file.
func ReceiveFile(ctx context.Context, body io.Reader) ([]byte, error) {
	return files.receive(ctx, body)
}

func (r fileReader) receive(ctx context.Context, body io.Reader) ([]byte, error) {
	length := int64(-1)
	if sized, ok := body.(sizedBody); ok {
		length = sized.length
	}
	if length > MaxFileBytes {
		return nil, &Error{Reason: FailedTooLarge}
	}
	if length >= 0 && length <= largeFileBytes {
		return readUpTo(body, length)
	}
	var start []byte
	if length < 0 { // Many sites compress a file and do not say how long it is.
		var err error
		if start, err = readUpTo(body, largeFileBytes); err != nil || len(start) < largeFileBytes {
			return slices.Clone(start), err
		}
	}
	select {
	case r.large <- struct{}{}:
		defer func() { <-r.large }()
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
	if length < 0 {
		return readPieces(body, start)
	}
	return readUpTo(body, length)
}

// readUpTo reads until the end or until the room is used. An answer that is cut off is an
// error of the reader, and not a short file.
func readUpTo(body io.Reader, room int64) ([]byte, error) {
	file, count := make([]byte, room), 0
	for count < len(file) {
		read, err := body.Read(file[count:])
		count += read
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return file[:count], nil
}

// readPieces reads the rest after the first piece, and puts all of them together.
func readPieces(body io.Reader, first []byte) ([]byte, error) {
	pieces, total := [][]byte{first}, len(first)
	for len(pieces[len(pieces)-1]) == largeFileBytes && total <= MaxFileBytes {
		piece, err := readUpTo(body, largeFileBytes)
		if err != nil {
			return nil, err
		}
		pieces, total = append(pieces, piece), total+len(piece)
	}
	if total > MaxFileBytes {
		return nil, &Error{Reason: FailedTooLarge}
	}
	return slices.Concat(pieces...), nil
}
