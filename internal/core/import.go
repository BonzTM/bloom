package core

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"
)

const (
	// ImportBatchSize bounds source reads and atomic database writes.
	ImportBatchSize = 500
	// MaxImportCursorBytes bounds durable source checkpoints.
	MaxImportCursorBytes = 512
	// MaxImportRecordIDBytes bounds source-owned idempotency keys.
	MaxImportRecordIDBytes = 256
	// MaxImportOriginRecordIDBytes bounds upstream source idempotency keys.
	MaxImportOriginRecordIDBytes = 128
	// MaxImportErrorBytes bounds operator-visible terminal failure text.
	MaxImportErrorBytes = 512
	// MaxImportUploadBytes bounds one Bloom export upload.
	MaxImportUploadBytes = 256 << 20
	// MaxImportArchiveEntryBytes bounds uncompressed Bloom JSONL entries.
	MaxImportArchiveEntryBytes = 4 << 30
	// MaxImportDecompressionRatio bounds ZIP expansion. A 10,000-record test of
	// Bloom's production encoders measured 55.33:1 for maximally repetitive
	// watches.jsonl and 29.95:1 for imports.jsonl. The 256:1 limit retains more
	// than four times the measured worst case while remaining below Deflate's
	// practical ceiling.
	MaxImportDecompressionRatio = 256
	// BloomExportFormatVersion is the ZIP manifest version Bloom writes and accepts.
	BloomExportFormatVersion = 1
	// MaxImportPlaybackSeconds is the plausible bound for one playback activity
	// across the Playback Reporting and statistics-backup importers.
	MaxImportPlaybackSeconds = int64(604_800)
	// ImportUploadChunkBytes is the fixed database chunk size.
	ImportUploadChunkBytes = 1 << 20
	// MaxImportUploadWriteChunks bounds one upload transaction to eight 1 MiB chunks (8 MiB).
	MaxImportUploadWriteChunks = 8
	// MaxOrphanImportUploadChunks bounds one worker cleanup transaction.
	MaxOrphanImportUploadChunks = 256
)

// ImportSource identifies a supported historical-watch source.
type ImportSource string

const (
	// ImportSourcePlaybackReporting reads the Jellyfin Playback Reporting plugin.
	ImportSourcePlaybackReporting ImportSource = "playback_reporting"
	// ImportSourceBloomExport reads a compressed Bloom export ZIP.
	ImportSourceBloomExport ImportSource = "bloom_export"
	// ImportSourceJellyfinUserData reads coarse per-user item play state.
	ImportSourceJellyfinUserData ImportSource = "jellyfin_userdata"
	// ImportSourceStatisticsBackup reads a database-staged statistics JSONL backup.
	ImportSourceStatisticsBackup ImportSource = "statistics_backup"
)

// storedStatisticsBackup is the value that stored rows and the exports of earlier
// versions hold for ImportSourceStatisticsBackup. Older binaries read only this
// value, so changing it needs a migration after the last of them stopped.
const storedStatisticsBackup = "jellystat"

// Stored returns the value that the database holds for the source.
func (s ImportSource) Stored() string {
	if s == ImportSourceStatisticsBackup {
		return storedStatisticsBackup
	}
	return string(s)
}

// ImportSourceFromStored returns the source for a value from the database or an
// export. The caller validates the result.
func ImportSourceFromStored(value string) ImportSource {
	if value == storedStatisticsBackup {
		return ImportSourceStatisticsBackup
	}
	return ImportSource(value)
}

// Valid reports whether the source is implemented by this slice.
func (s ImportSource) Valid() bool {
	return s == ImportSourcePlaybackReporting || s == ImportSourceBloomExport ||
		s == ImportSourceJellyfinUserData || s == ImportSourceStatisticsBackup
}

// ImportState is the durable lifecycle state of one import job.
type ImportState string

const (
	// ImportPending is waiting for a worker lease.
	ImportPending ImportState = "pending"
	// ImportRunning has an active or recoverable worker lease.
	ImportRunning ImportState = "running"
	// ImportCompleted finished without a terminal source error.
	ImportCompleted ImportState = "completed"
	// ImportFailed stopped after a terminal source or persistence error.
	ImportFailed ImportState = "failed"
	// ImportCancelled was cancelled by an administrator.
	ImportCancelled ImportState = "cancelled"
)

// Terminal reports whether no worker may claim the job again.
func (s ImportState) Terminal() bool {
	return s == ImportCompleted || s == ImportFailed || s == ImportCancelled
}

// Valid reports whether the state belongs to the persisted set.
func (s ImportState) Valid() bool {
	return s == ImportPending || s == ImportRunning || s.Terminal()
}

// ImportJob records resumable progress through one source.
type ImportJob struct {
	ID, MediaServerID, RequestedBy string
	Source                         ImportSource
	State                          ImportState
	Cursor                         string
	Read, Imported, Skipped        int64
	Duplicate                      int64
	// UnresolvedLibrary counts rows skipped because their library could not be
	// resolved while the media server had at least one excluded library.
	UnresolvedLibrary     int64
	LastError, LeaseToken string
	LeaseExpiresAt        *time.Time
	CreatedAt, UpdatedAt  time.Time
	StartedAt, FinishedAt *time.Time
}

// Valid reports whether a job can safely cross the persistence boundary.
func (j ImportJob) Valid() bool {
	if !ValidID(j.ID) || !ValidID(j.MediaServerID) || !ValidID(j.RequestedBy) ||
		!j.Source.Valid() || !j.State.Valid() || !validImportText(j.Cursor, MaxImportCursorBytes) ||
		!validImportText(j.LastError, MaxImportErrorBytes) ||
		min(j.Read, j.Imported, j.Skipped, j.Duplicate, j.UnresolvedLibrary) < 0 ||
		!validImportCounters(j) || j.CreatedAt.IsZero() || j.UpdatedAt.IsZero() {
		return false
	}
	if j.State == ImportPending && (j.StartedAt != nil || j.FinishedAt != nil ||
		j.LeaseToken != "" || j.LeaseExpiresAt != nil) {
		return false
	}
	if j.State == ImportRunning && (j.StartedAt == nil || j.FinishedAt != nil ||
		!validImportText(j.LeaseToken, 128) || j.LeaseToken == "" || j.LeaseExpiresAt == nil) {
		return false
	}
	return !j.State.Terminal() || (j.FinishedAt != nil && j.LeaseToken == "" && j.LeaseExpiresAt == nil)
}

func validImportCounters(job ImportJob) bool {
	if job.Imported > job.Read || job.Skipped > job.Read-job.Imported {
		return false
	}
	return job.Duplicate == job.Read-job.Imported-job.Skipped && job.UnresolvedLibrary <= job.Skipped
}

// ImportCursor is the newest-first list position.
type ImportCursor struct {
	CreatedAt time.Time
	ID        string
}

// ImportListQuery describes one bounded job page.
type ImportListQuery struct {
	Before        *ImportCursor
	MediaServerID string
	PageSize      int
}

// ImportUploadChunk is one bounded piece of a database-staged upload.
type ImportUploadChunk struct {
	ID        string
	Index     int64
	Bytes     []byte
	CreatedAt time.Time
}

// ImportUploadInfo describes one complete database-staged upload.
type ImportUploadInfo struct {
	ID         string
	Size       int64
	ChunkCount int64
}

// ImportLease grants one worker temporary ownership of a job.
type ImportLease struct {
	Token     string
	ExpiresAt time.Time
}

// ImportedWatch is a source record normalized for atomic persistence.
type ImportedWatch struct {
	RecordID, OriginRecordID string
	// PriorSource and PriorRecordID name the record that the exporting Bloom had
	// imported. They are empty for a watch that it recorded itself.
	PriorSource                  ImportSource
	PriorRecordID                string
	MediaUserID, Username        string
	DeviceID, DeviceName, Client string
	ItemID, ItemName, ItemType   string
	SeriesID, SeriesName         string
	LibraryID, LibraryName       string
	SeasonNumber, EpisodeNumber  *int32
	PlayMethod                   PlayMethod
	Stream                       *StreamDetails
	StartedAt                    time.Time
	EndedAt                      *time.Time
	Runtime                      *time.Duration
	Duration, LastPosition       time.Duration
}

// Valid reports whether the normalized source record fits the watch schema.
func (w ImportedWatch) Valid() bool {
	if !validImportText(w.RecordID, MaxImportRecordIDBytes) || w.RecordID == "" ||
		!validImportText(w.OriginRecordID, MaxImportOriginRecordIDBytes) ||
		(w.PriorSource != "" && !w.PriorSource.Valid()) || (w.PriorSource == "") != (w.PriorRecordID == "") ||
		!validImportText(w.PriorRecordID, MaxImportRecordIDBytes) ||
		!validImportIdentity(w.MediaUserID) || !validImportIdentity(w.ItemID) ||
		!validImportText(w.DeviceID, MaxPlaybackDeviceIDBytes) || !validImportValue(w.Username) ||
		!validImportValue(w.DeviceName) || !validImportValue(w.Client) ||
		!validImportValue(w.ItemName) || !validImportValue(w.ItemType) ||
		!validCatalogOptionalID(w.SeriesID) || !validImportValue(w.SeriesName) || !w.PlayMethod.Valid() ||
		w.StartedAt.IsZero() || w.Duration < 0 || w.LastPosition < 0 ||
		(w.Runtime != nil && *w.Runtime < 0) {
		return false
	}
	if (w.LibraryID == "" && w.LibraryName != "") ||
		(w.LibraryID != "" && (!ValidLibraryID(w.LibraryID) || !validImportValue(w.LibraryName))) {
		return false
	}
	if w.EndedAt != nil && w.EndedAt.Before(w.StartedAt) {
		return false
	}
	return w.Stream == nil || w.Stream.Valid()
}

func validImportIdentity(value string) bool {
	return value != "" && len(value) <= 256 && validImportValue(value)
}

func validImportValue(value string) bool {
	return len(value) <= 500 && utf8.ValidString(value) && stringsIndexControl(value) < 0
}

func validImportText(value string, limit int) bool {
	return len(value) <= limit && utf8.ValidString(value) && stringsIndexControl(value) < 0
}

// ImportBatch is one atomic watch-and-checkpoint commit.
type ImportBatch struct {
	JobID, LeaseToken, Cursor string
	Source                    ImportSource
	MediaServerID             string
	Records                   []ImportedWatch
	Skipped                   int64
	// UnresolvedLibrary is the subset of Skipped records rejected because
	// library exclusions were active and their library could not be resolved.
	UnresolvedLibrary   int64
	ResumeWindow        time.Duration
	Now, LeaseExpiresAt time.Time
}

// ImportBatchResult contains the cumulative durable counters.
type ImportBatchResult struct {
	Read, Imported, Skipped, Duplicate, UnresolvedLibrary int64
}

// ImportStore is the durable job, lease, and atomic batch seam.
type ImportStore interface {
	CreateImport(context.Context, ImportJob) error
	CreateUploadedImport(context.Context, ImportJob, string) error
	ListImports(context.Context, ImportListQuery) ([]ImportJob, error)
	GetImport(context.Context, string) (ImportJob, error)
	CancelImport(context.Context, string, time.Time) (ImportJob, error)
	ClaimImport(context.Context, ImportLease, time.Time) (ImportJob, error)
	RenewImportLease(context.Context, string, ImportLease, time.Time) error
	CommitImportBatch(context.Context, ImportBatch) (ImportBatchResult, error)
	FinishImport(context.Context, string, string, ImportState, string, time.Time) error
	WriteImportUploadChunks(context.Context, []ImportUploadChunk) error
	ImportUploadInfo(context.Context, string) (ImportUploadInfo, error)
	ReadImportUploadChunk(context.Context, string, int64) ([]byte, error)
	DeleteImportUpload(context.Context, string) error
	DeleteOrphanImportUploads(context.Context, time.Time, int) (int64, error)
}

var (
	// ErrImportInProgress rejects a second active job for one server and source.
	ErrImportInProgress = errors.New("import in progress")
	// ErrImportLeaseLost reports cancellation or ownership loss between batches.
	ErrImportLeaseLost = errors.New("import lease lost")
	// ErrImportPluginMissing reports a terminal Playback Reporting absence.
	ErrImportPluginMissing = errors.New("playback reporting plugin is not installed")
	// ErrImportStore classifies persistence failures that workers should retry.
	ErrImportStore = errors.New("import store failure")
	// ErrImportRecordCountMismatch reports a truncated or inconsistent Bloom export.
	ErrImportRecordCountMismatch = errors.New("bloom export record count mismatch")
)

// SafeImportError returns bounded operator text without source bodies or secrets.
func SafeImportError(err error) string {
	switch {
	case errors.Is(err, ErrImportPluginMissing):
		return "Playback Reporting plugin is not installed"
	case errors.Is(err, ErrInvalidArgument):
		return "source data is invalid"
	case errors.Is(err, ErrImportRecordCountMismatch):
		return "Bloom export watch record count does not match summary"
	default:
		return "import failed; see server logs"
	}
}

// PlaybackReportingPage carries one bounded plugin page and its source cursor.
type PlaybackReportingPage struct {
	Records []ImportedWatch
	Cursor  int64
	Skipped int64
}

// PlaybackReportingReader reads one bounded plugin page.
type PlaybackReportingReader interface {
	PlaybackReporting(context.Context, int64, int) (PlaybackReportingPage, error)
}

// ImportSourceReader reads one normalized page and returns its next cursor.
type ImportSourceReader interface {
	ReadImportBatch(context.Context, ImportJob) ([]ImportedWatch, string, int64, error)
}

// ImportLibraryResolver supplies a known catalog library for an imported item.
type ImportLibraryResolver interface {
	ResolveImportLibrary(context.Context, string, string) (string, bool, error)
}
