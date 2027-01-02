package db

import (
	"context"
	"errors"
	"fmt"
)

// errTooLate says that the database is not the cause: the time was over before the call,
// for example because a password hash took all of it.
var errTooLate = fmt.Errorf("the time of the request was over before it asked the database: %w", context.DeadlineExceeded)

// inTime returns the context for a call to a pool. database/sql returns the error of a
// context that is over as it is, and busyError could not tell it from a wait that took
// too long. So a context that is over already gets an error that says so.
func inTime(ctx context.Context) context.Context {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return lateContext{ctx}
	}
	return ctx
}

type lateContext struct{ context.Context }

// Err implements context.Context.
func (lateContext) Err() error { return errTooLate }
