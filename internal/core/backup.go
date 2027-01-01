package core

import (
	"context"
	"errors"
	"time"
)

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

// Restore is the one record that a restore adds. What waited in the backup can have
// happened since, so work that must not happen twice looks at it.
type Restore struct {
	ID              string
	BackupCreatedAt time.Time
	RestoredAt      time.Time
}

// The reasons why a restore is refused. Each leaves the database as it was.
var (
	ErrRestoreNotEmpty     = errors.New("there is a database already; a restore needs a new one")
	ErrRestoreLaterVersion = errors.New("the backup is from a later version of Bloom; use that version or a newer one")
	ErrRestoreDamaged      = errors.New("the file is not a complete backup of Bloom")
	ErrRestoreText         = errors.New("PostgreSQL cannot hold a text of this backup; restore it into SQLite")
	ErrRestoreWrongKey     = errors.New("BLOOM_SECRET_KEY is not the key of this backup, so its stored credentials could not be read")
)

// AddRecord adds one record. It does not keep values.
type AddRecord func(ctx context.Context, table BackupTable, values []any) error

// BackupTarget is the destination of a restore.
type BackupTarget interface {
	// CheckRestore refuses a destination that exists, and changes nothing.
	CheckRestore(ctx context.Context) error
	// Restore builds the database in a private place: the schema, every record that load
	// adds, and the upgrade. Then it publishes all of it in one step. Until then, and
	// after every error, the destination is as it was.
	Restore(ctx context.Context, schema BackupSchema, restore Restore, load func(AddRecord) error) error
}
