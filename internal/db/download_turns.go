package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

const (
	maxDueForEachClient = 100
	// unrealWait is longer than every turn, and than the pause between two looks. A record that
	// waits longer was made while the clock was ahead, such as before a restore on another host.
	unrealWait = 15 * time.Minute
)

// SettleDownloads begins with the restored ones, so that they say why they are uncertain.
func (s *downloads) SettleDownloads(ctx context.Context, at time.Time) (int, error) {
	at = core.NormalizeTime(at)
	var interrupted, restored int64
	var interruptedErr, restoredErr error
	if s.postgres != nil {
		restored, restoredErr = s.postgres.SettleRestoredDownloads(ctx, postgres.SettleRestoredDownloadsParams{Reason: core.DownloadReasonRestored, SettledAt: at})
		interrupted, interruptedErr = s.postgres.SettleInterruptedDownloads(ctx, postgres.SettleInterruptedDownloadsParams{Reason: core.DownloadReasonInterrupted, SettledAt: at, UnrealAt: at.Add(unrealWait)})
	} else {
		text := formatSQLiteTime(at)
		restored, restoredErr = s.sqlite.SettleRestoredDownloads(ctx, sqlite.SettleRestoredDownloadsParams{Reason: core.DownloadReasonRestored, SettledAt: text})
		interrupted, interruptedErr = s.sqlite.SettleInterruptedDownloads(ctx, sqlite.SettleInterruptedDownloadsParams{Reason: core.DownloadReasonInterrupted, SettledAt: text, UnrealAt: formatSQLiteTime(at.Add(unrealWait))})
	}
	return int(interrupted + restored), wrapDB("settle downloads", errors.Join(interruptedErr, restoredErr))
}

func (s *downloads) DueDownloads(ctx context.Context, at time.Time, forEachClient int) ([]core.DueDownload, error) {
	const operation = "list due downloads"
	if forEachClient < 1 || forEachClient > maxDueForEachClient {
		return nil, core.ErrInvalidArgument
	}
	at, unreal := core.NormalizeTime(at), core.NormalizeTime(at.Add(unrealWait))
	var due []core.DueDownload
	if s.postgres != nil {
		rows, err := s.postgres.DueDownloads(ctx, postgres.DueDownloadsParams{DueAt: at, UnrealAt: unreal, ForEachClient: int32(forEachClient)})
		for _, row := range rows {
			due = append(due, core.DueDownload(row))
		}
		return due, wrapDB(operation, err)
	}
	rows, err := s.sqlite.DueDownloads(ctx, sqlite.DueDownloadsParams{DueAt: formatSQLiteTime(at), UnrealAt: formatSQLiteTime(unreal), ForEachClient: int64(forEachClient)})
	for _, row := range rows {
		due = append(due, core.DueDownload(row))
	}
	return due, wrapDB(operation, err)
}

func (s *downloads) ClaimDownload(ctx context.Context, claim core.DownloadClaim) (core.Download, bool, error) {
	at, until, unreal := core.NormalizeTime(claim.At), core.NormalizeTime(claim.Until), core.NormalizeTime(claim.At.Add(unrealWait))
	var rows int64
	var err error
	if s.postgres != nil {
		rows, err = s.postgres.ClaimDownload(ctx, postgres.ClaimDownloadParams{ID: claim.ID, ClaimedAt: at, UntilAt: until, UnrealAt: unreal})
	} else {
		rows, err = s.sqlite.ClaimDownload(ctx, sqlite.ClaimDownloadParams{
			ID: claim.ID, ClaimedAt: formatSQLiteTime(at), UntilAt: formatSQLiteTime(until), UnrealAt: formatSQLiteTime(unreal),
		})
	}
	if err != nil || rows == 0 {
		return core.Download{}, false, wrapDB("claim download", err)
	}
	// Nobody else changes its turn now, and the intent asks for the claim again.
	download, err := s.GetDownload(ctx, claim.ID)
	return download, err == nil, err
}

func (s *downloads) StartDownload(ctx context.Context, claim core.DownloadClaim, intent core.DownloadIntent) (bool, error) {
	at, until, claimed := core.NormalizeTime(intent.At), core.NormalizeTime(intent.Until), core.NormalizeTime(claim.Until)
	var rows int64
	var err error
	if s.postgres != nil {
		rows, err = s.postgres.StartDownload(ctx, postgres.StartDownloadParams{
			ID: claim.ID, ClaimUntil: claimed, IntentAt: postgresNullableTime(&at), StartedAt: at, UntilAt: until, HashOne: intent.Hashes.One, HashTwo: intent.Hashes.Two,
		})
	} else {
		rows, err = s.sqlite.StartDownload(ctx, sqlite.StartDownloadParams{
			ID: claim.ID, ClaimUntil: formatSQLiteTime(claimed), IntentAt: sqliteNullableTime(&at), StartedAt: formatSQLiteTime(at), UntilAt: formatSQLiteTime(until),
			HashOne: intent.Hashes.One, HashTwo: intent.Hashes.Two,
		})
	}
	return rows == 1, wrapDB("store the intent of a download", err)
}

// keepsRef is the rule of core for a result.
func keepsRef(outcome core.DownloadOutcome) bool {
	return !outcome.RefUseless && core.KeepsReleaseRef(outcome.Phase, "")
}

func (s *downloads) EndDownloadTurn(ctx context.Context, claim core.DownloadClaim, outcome core.DownloadOutcome) error {
	const operation = "end the turn of a download"
	if outcome.Phase != core.DownloadWaiting && outcome.Phase != core.DownloadNotAccepted {
		return fmt.Errorf("%s: %w", operation, core.ErrInvalidArgument)
	}
	until, next, at := core.NormalizeTime(claim.Until), core.NormalizeTime(outcome.NextTryAt), core.NormalizeTime(outcome.At)
	var err error
	if s.postgres != nil {
		_, err = s.postgres.EndDownloadTurn(ctx, postgres.EndDownloadTurnParams{
			ID: claim.ID, ClaimUntil: until, Phase: string(outcome.Phase), Reason: outcome.Reason, Tries: int64(outcome.Tries),
			NextTryAt: next, EndedAt: at, KeepRef: boolToInt32(keepsRef(outcome)),
		})
	} else {
		_, err = s.sqlite.EndDownloadTurn(ctx, sqlite.EndDownloadTurnParams{
			ID: claim.ID, ClaimUntil: formatSQLiteTime(until), Phase: string(outcome.Phase), Reason: outcome.Reason, Tries: int64(outcome.Tries),
			NextTryAt: formatSQLiteTime(next), EndedAt: formatSQLiteTime(at), KeepRef: boolToInt64(keepsRef(outcome)),
		})
	}
	return wrapDB(operation, err)
}

// EndDownloadSend takes the intent away only after a clear answer that no job exists.
func (s *downloads) EndDownloadSend(ctx context.Context, intent core.DownloadIntent, outcome core.DownloadOutcome) error {
	const operation = "store the result of a send"
	canHaveJob := outcome.Phase == core.DownloadFollowing || outcome.Phase == core.DownloadUnclear
	if !canHaveJob && outcome.Phase != core.DownloadWaiting && outcome.Phase != core.DownloadNotAccepted ||
		(outcome.Phase == core.DownloadFollowing) != (outcome.JobID != "") {
		return fmt.Errorf("%s: %w", operation, core.ErrInvalidArgument)
	}
	started, next, at := core.NormalizeTime(intent.At), core.NormalizeTime(outcome.NextTryAt), core.NormalizeTime(outcome.At)
	updated, err := s.answerTime(ctx, intent.ID, outcome)
	if err != nil {
		return wrapDB(operation, err)
	}
	if s.postgres != nil {
		_, err = s.postgres.EndDownloadSend(ctx, postgres.EndDownloadSendParams{
			ID: intent.ID, IntentAt: postgresNullableTime(&started), Phase: string(outcome.Phase), Reason: outcome.Reason, Tries: int64(outcome.Tries),
			NextTryAt: next, JobID: outcome.JobID, EndedAt: at, UpdatedAt: updated, KeepIntent: boolToInt32(canHaveJob), KeepRef: boolToInt32(keepsRef(outcome)),
		})
	} else {
		_, err = s.sqlite.EndDownloadSend(ctx, sqlite.EndDownloadSendParams{
			ID: intent.ID, IntentAt: sqliteNullableTime(&started), Phase: string(outcome.Phase), Reason: outcome.Reason, Tries: int64(outcome.Tries),
			NextTryAt: formatSQLiteTime(next), JobID: outcome.JobID, EndedAt: formatSQLiteTime(at), UpdatedAt: formatSQLiteTime(updated), KeepIntent: boolToInt64(canHaveJob), KeepRef: boolToInt64(keepsRef(outcome)),
		})
	}
	if err == nil && canHaveJob {
		err = s.hurryLook(ctx, intent.ID, at)
	}
	return wrapDB(operation, err)
}

// answerTime is when a send ended. An answer of a client never gets an earlier time than the
// one before it, because the alerts ask for the newest ones, and the clock can go back.
func (s *downloads) answerTime(ctx context.Context, downloadID string, outcome core.DownloadOutcome) (time.Time, error) {
	const refused = string(core.DownloadClientRejected)
	at := core.NormalizeTime(outcome.At)
	if outcome.Phase != core.DownloadFollowing && (outcome.Phase != core.DownloadNotAccepted || outcome.Reason != refused) {
		return at, nil
	}
	var last time.Time
	var err error
	if s.postgres != nil {
		last, err = s.postgres.LastDownloadAnswer(ctx, postgres.LastDownloadAnswerParams{DownloadID: downloadID, RefusedReason: refused})
	} else {
		var text string
		if text, err = s.sqlite.LastDownloadAnswer(ctx, sqlite.LastDownloadAnswerParams{DownloadID: downloadID, RefusedReason: refused}); err == nil {
			last, err = parseSQLiteTime(text)
		}
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return at, nil
	case err != nil:
		return time.Time{}, err
	case at.After(last):
		return at, nil
	default:
		return last.Add(core.TimestampPrecision).UTC(), nil
	}
}

// hurryLook is a statement of its own. In one transaction, it would lock the download before
// its client, and the creation of a download locks them the other way round.
func (s *downloads) hurryLook(ctx context.Context, downloadID string, at time.Time) error {
	if s.postgres != nil {
		return s.postgres.HurryDownloadClientLook(ctx, postgres.HurryDownloadClientLookParams{DownloadID: downloadID, At: at})
	}
	return s.sqlite.HurryDownloadClientLook(ctx, sqlite.HurryDownloadClientLookParams{DownloadID: downloadID, At: formatSQLiteTime(at)})
}

func (s *downloads) FollowedClients(ctx context.Context, givenUpAfter time.Time) ([]core.FollowedClient, error) {
	var followed []core.FollowedClient
	if s.postgres != nil {
		rows, err := s.postgres.FollowedDownloadClients(ctx, core.NormalizeTime(givenUpAfter))
		for _, row := range rows {
			followed = append(followed, core.FollowedClient{ID: row.ID, Open: row.HasOpen != 0})
		}
		return followed, wrapDB("list followed download clients", err)
	}
	rows, err := s.sqlite.FollowedDownloadClients(ctx, formatSQLiteTime(givenUpAfter))
	for _, row := range rows {
		followed = append(followed, core.FollowedClient{ID: row.ID, Open: row.HasOpen != 0})
	}
	return followed, wrapDB("list followed download clients", err)
}

func (s *downloads) ClaimClientLook(ctx context.Context, clientID string, at, next time.Time) (int64, error) {
	unreal := at.Add(unrealWait)
	var numbers []int64
	var err error
	if s.postgres != nil {
		numbers, err = s.postgres.ClaimDownloadClientLook(ctx, postgres.ClaimDownloadClientLookParams{
			ID: clientID, ClaimedAt: core.NormalizeTime(at), NextAt: core.NormalizeTime(next), UnrealAt: core.NormalizeTime(unreal),
		})
	} else {
		numbers, err = s.sqlite.ClaimDownloadClientLook(ctx, sqlite.ClaimDownloadClientLookParams{
			ID: clientID, ClaimedAt: formatSQLiteTime(at), NextAt: formatSQLiteTime(next), UnrealAt: formatSQLiteTime(unreal),
		})
	}
	if err != nil || len(numbers) == 0 {
		return 0, wrapDB("claim the look at a download client", err)
	}
	return numbers[0], nil
}

func (s *downloads) RecordDownloadJob(ctx context.Context, clientID string, mark core.DownloadMark, jobID string, look core.DownloadLook) error {
	const operation = "record the job of a download"
	if look.At.IsZero() || look.Number < 1 || (jobID == "" || look.State == "") && look.Skipped == "" {
		return fmt.Errorf("%s: %w", operation, core.ErrInvalidArgument)
	}
	if look.Skipped != "" {
		return wrapDB(operation, s.recordSkipped(ctx, clientID, mark, look, func() {}))
	}
	if look.Location == "" {
		before, err := s.downloadByMark(ctx, clientID, mark)
		if errors.Is(err, core.ErrNotFound) {
			return nil
		}
		if err != nil {
			return wrapDB(operation, err)
		}
		look.Location = before.Look.Location // A person still has to find the files.
	}
	return wrapDB(operation, s.recordJob(ctx, clientID, mark, jobID, look, look.Number-1))
}

// recordSkipped keeps what the last full look said. between runs after that is read, for a test.
func (s *downloads) recordSkipped(ctx context.Context, clientID string, mark core.DownloadMark, now core.DownloadLook, between func()) error {
	before, err := s.downloadByMark(ctx, clientID, mark)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil || before.Look.Number >= now.Number {
		return err
	}
	between()
	look := before.Look
	look.Skipped, look.At, look.Number = now.Skipped, now.At, now.Number
	if look.State == "" {
		look.State = core.DownloadUnknown
	}
	return s.recordJob(ctx, clientID, mark, before.JobID, look, before.Look.Number)
}

// recordJob changes nothing when the stored look has a higher number than replaces. For a full
// look, that is every older one. A skipped one must find the look that it read.
func (s *downloads) recordJob(ctx context.Context, clientID string, mark core.DownloadMark, jobID string, look core.DownloadLook, replaces int64) error {
	encoded, err := json.Marshal(look)
	if err != nil {
		return err
	}
	at, keep := core.NormalizeTime(look.At), core.KeepsReleaseRef(core.DownloadFollowing, look.State)
	if s.postgres != nil {
		_, err = s.postgres.RecordDownloadJob(ctx, postgres.RecordDownloadJobParams{
			ClientID: clientID, Mark: string(mark), JobID: jobID, JobState: string(look.State), Look: string(encoded), LookedAt: postgresNullableTime(&at), LookNumber: look.Number, Replaces: replaces, KeepRef: boolToInt32(keep),
		})
	} else {
		_, err = s.sqlite.RecordDownloadJob(ctx, sqlite.RecordDownloadJobParams{
			ClientID: clientID, Mark: string(mark), JobID: jobID, JobState: string(look.State), Look: string(encoded), LookedAt: sqliteNullableTime(&at), LookNumber: look.Number, Replaces: replaces, KeepRef: boolToInt64(keep),
		})
	}
	return err
}

func (s *downloads) downloadByMark(ctx context.Context, clientID string, mark core.DownloadMark) (core.Download, error) {
	var row postgres.GetDownloadRow
	var err error
	if s.postgres != nil {
		var found postgres.GetDownloadByMarkRow
		found, err = s.postgres.GetDownloadByMark(ctx, postgres.GetDownloadByMarkParams{ClientID: clientID, Mark: string(mark)})
		row = postgres.GetDownloadRow(found)
	} else {
		var found sqlite.GetDownloadByMarkRow
		if found, err = s.sqlite.GetDownloadByMark(ctx, sqlite.GetDownloadByMarkParams{ClientID: clientID, Mark: string(mark)}); err == nil {
			row, err = sqliteDownloadRow(sqlite.GetDownloadRow(found))
		}
	}
	if err != nil {
		return core.Download{}, mapNotFound("get download by mark", err)
	}
	return downloadOf(row)
}
