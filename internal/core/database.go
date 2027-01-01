package core

import "errors"

// ErrDatabaseBusy means that the database stayed locked until the time of the
// caller was over. The same call can work a moment later.
var ErrDatabaseBusy = errors.New("database is busy")
