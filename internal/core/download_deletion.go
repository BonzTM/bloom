package core

import (
	"context"
	"errors"
)

// ErrDownloadFilesChanged reports that the files are not as they were when somebody was asked, or
// that nobody may delete them now. Nothing was deleted.
var ErrDownloadFilesChanged = errors.New("the files have changed since the question about their deletion")

// ErrDownloadFilesLeft reports that the job is gone, and its files can still be there. Some clients
// say yes before they delete anything, and nothing when it fails.
var ErrDownloadFilesLeft = errors.New("the job is gone, and its files can still be there")

// DownloadDeletionRefusal is why the files of a job must stay. The job itself can still leave its
// client.
type DownloadDeletionRefusal string

const (
	// DownloadFilesShared is another job of this client that has one of the files.
	DownloadFilesShared DownloadDeletionRefusal = "shared"
	// DownloadFilesCrowded is a folder with so many other jobs that Bloom does not read them all.
	DownloadFilesCrowded DownloadDeletionRefusal = "crowded"
	// DownloadFilesBusy is a job whose files the client checks or moves now.
	DownloadFilesBusy DownloadDeletionRefusal = "busy"
	// DownloadFilesMissing is a client that finds none of the files now. Its disk can be away, and
	// then they are only hidden.
	DownloadFilesMissing DownloadDeletionRefusal = "missing"
	// DownloadFilesUnknown is a client that does not say exactly which files it has.
	DownloadFilesUnknown DownloadDeletionRefusal = "unknown"
)

// DownloadDeletionPlan is what would be gone. Without a refusal, Fingerprint names exactly these
// files of exactly this job.
type DownloadDeletionPlan struct {
	Files       []DownloadFile
	Fingerprint string
	// Trash says that the client moves them to its trash, where they still take space.
	Trash   bool
	Refusal DownloadDeletionRefusal
}

// DownloadFileDeleter is a client that can delete the files of one job and no others.
type DownloadFileDeleter interface {
	// PlanDeletion changes nothing.
	PlanDeletion(ctx context.Context, job DownloadJobRef) (DownloadDeletionPlan, error)
	// RemoveWithFiles reads everything again directly before. When the fingerprint is another one
	// now, it returns ErrDownloadFilesChanged, and nothing has happened. Without an error, it has
	// seen that the files are gone, and trash says that they are in the trash of the client.
	// ErrDownloadFilesLeft is for when it has not.
	RemoveWithFiles(ctx context.Context, job DownloadJobRef, fingerprint string) (trash bool, err error)
}
