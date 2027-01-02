package definition

import (
	"bytes"
	"context"
	"errors"
	"time"

	"golang.org/x/net/html"
)

// ReadJSON runs work on an answer of a site that has code of its own, within the limits of
// all answers together. It first checks the size of the answer and the number of its parts,
// so work can use the library.
func (r *Reader) ReadJSON(ctx context.Context, data []byte, work func() error) error {
	return r.within(ctx, data, func(ctx context.Context) error {
		if _, err := parseJSON(ctx, data); err != nil {
			return err
		}
		return work()
	})
}

// ReadPage is ReadJSON for a web page, which work gets as a tree.
func (r *Reader) ReadPage(ctx context.Context, data []byte, work func(page *html.Node) error) error {
	return r.within(ctx, data, func(ctx context.Context) error {
		page, err := parsePage(ctx, bytes.ToValidUTF8(data, []byte("\ufffd")))
		if err != nil {
			return err
		}
		return work(page)
	})
}

func (r *Reader) within(ctx context.Context, data []byte, work func(ctx context.Context) error) (err error) {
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
	err = work(limited)
	if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return ErrTooSlow
	}
	return err
}

// PlainCookie is the cookie of a browser as it goes into the header.
func PlainCookie(entered string) string { return plainCookie(entered) }

// Size reads one that a page shows to a person, such as "1.2 GB", as it does for a definition.
func Size(shown string) (int64, bool) { return parseSize(shown) }

// Count reads a number that a page shows, such as "1,234".
func Count(shown string) *int { return parseCount(shown) }

// Ago reads an age that a page shows, such as "2 hours ago".
func Ago(shown string, now time.Time) (time.Time, bool) { return parseAgo(shown, now) }
