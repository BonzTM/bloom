package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"
)

// sealSize is the length of the comment at the end of the zip: the SHA-256 of every
// byte before it, in hexadecimal. So each changed byte of the file shows, also one that
// belongs to no record.
const sealSize = 2 * sha256.Size

// seal passes a file on, except for its last bytes, where the comment is.
type seal struct {
	out  io.Writer
	sum  hash.Hash
	last []byte
}

func newSeal(out io.Writer) *seal { return &seal{out: out, sum: sha256.New()} }

func (s *seal) Write(data []byte) (int, error) {
	s.last = append(s.last, data...)
	if ready := len(s.last) - sealSize; ready > 0 {
		_, _ = s.sum.Write(s.last[:ready]) // A hash returns no error.
		if _, err := s.out.Write(s.last[:ready]); err != nil {
			return 0, err
		}
		s.last = append(s.last[:0], s.last[ready:]...)
	}
	return len(data), nil
}

// text is the comment that belongs to what has passed.
func (s *seal) text() string { return hex.EncodeToString(s.sum.Sum(nil)) }

// close writes the comment in the place of the one that is there.
func (s *seal) close() error {
	_, err := io.WriteString(s.out, s.text())
	return err
}
