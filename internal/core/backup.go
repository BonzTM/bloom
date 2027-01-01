package core

import "context"

// BackupKind says how a backup writes the values of one column. It is the same for
// both databases: a truth value is the integer 0 or 1, and a time is a text in UTC
// with six digits after the second.
type BackupKind string

// The kinds of values in a backup.
const (
	BackupText    BackupKind = "text"
	BackupInteger BackupKind = "integer"
	BackupReal    BackupKind = "real"
	BackupBytes   BackupKind = "bytes"
)

// BackupColumn is one column of a table in a backup.
type BackupColumn struct {
	Name string     `json:"name"`
	Kind BackupKind `json:"kind"`
}

// BackupTable is one table in a backup, with its columns in the order of their values.
type BackupTable struct {
	Name    string         `json:"name"`
	Columns []BackupColumn `json:"columns"`
}

// BackupSchema is the shape of the records. A table comes after each table that it
// refers to, so that the records can be added in this order.
type BackupSchema struct {
	Version int64         `json:"schema_version"`
	Tables  []BackupTable `json:"tables"`
}

// BackupSnapshot is every record of one moment.
type BackupSnapshot interface {
	Schema() BackupSchema
	// ReadRecords calls add with each record of a table. A value is nil, a string, an
	// int64, a float64, or a []byte, as its column says. The next call reuses values.
	ReadRecords(ctx context.Context, table BackupTable, add func(values []any) error) error
}

// BackupSource opens a snapshot for the time of one call. Others can write meanwhile.
type BackupSource interface {
	ReadSnapshot(ctx context.Context, read func(BackupSnapshot) error) error
}
