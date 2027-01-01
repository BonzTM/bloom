package runtime

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/BonzTM/bloom/internal/backup"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const restoreCommand = "restore"

const restoreHelp = `Usage: bloom restore [--yes] < bloom-backup.zip

Makes a new database with every record of a backup, exactly as it was. In SQLite, the file
must not exist. In PostgreSQL, Bloom must have no tables there. The database can be SQLite or PostgreSQL. Each fits every backup. Bloom must have the
BLOOM_SECRET_KEY of the backup, and the same version or a newer one.

WARNING: Everything that was removed after the backup comes back and works again:
accounts, sessions, invites, links, and credentials. Stop the old Bloom first.

  --yes   do not ask; a container without a terminal needs it

Exit codes: 0 restored, 1 failed, 3 not confirmed, 4 database exists, 5 wrong
BLOOM_SECRET_KEY, 6 file damaged or cut, 7 backup of a later version, 8 text that
PostgreSQL cannot hold. Without exit code 0, there is no new database.
`

const restoreQuestion = `This restores the backup of %s.
Everything that was removed or revoked since then comes back and works again.
Stop the old Bloom first. Two of them would do the same work.
`

var errRestoreNotConfirmed = errors.New("the restore was not confirmed; nothing changed")

// restoreExitCodes tell a script why a restore was refused.
var restoreExitCodes = []struct {
	reason error
	code   int
}{
	{errRestoreNotConfirmed, 3},
	{core.ErrRestoreNotEmpty, 4},
	{core.ErrRestoreWrongKey, 5},
	{core.ErrRestoreDamaged, 6},
	{core.ErrRestoreLaterVersion, 7},
	{core.ErrRestoreText, 8},
}

// ExitCode is the exit code of the process for an error of Execute.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	for _, known := range restoreExitCodes {
		if errors.Is(err, known.reason) {
			return known.code
		}
	}
	return 1
}

func executeRestore(ctx context.Context, args []string, streams Streams, input CommandInput) error {
	confirmed := false
	flags := flag.NewFlagSet(restoreCommand, flag.ContinueOnError)
	flags.BoolVar(&confirmed, "yes", false, "")
	help, err := parseFileCommand(flags, args, consoleStream(streams), restoreHelp)
	if help || err != nil {
		return err
	}
	if input.File == nil {
		return errors.New("restore: standard input is a terminal; read from a file: bloom restore < bloom-backup.zip")
	}
	cfg, err := config.Load(nil)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	confirm := func(header backup.Header) error {
		return confirmRestore(consoleStream(streams), header, confirmed, input.Confirm)
	}
	return restoreBackup(ctx, cfg, input.File, confirm, telemetry.NewLogger(streams.Log, cfg.Telemetry))
}

// confirmRestore asks a person at the terminal, because the backup comes from
// standard input.
func confirmRestore(console io.Writer, header backup.Header, confirmed bool, ask func(question string) (bool, error)) error {
	if _, err := fmt.Fprintf(console, restoreQuestion, header.CreatedAt.UTC().Format(time.RFC1123)); err != nil {
		return fmt.Errorf("say what the restore does: %w", err)
	}
	if confirmed {
		return nil
	}
	if ask == nil {
		return fmt.Errorf("%w; there is no terminal to ask, so add --yes", errRestoreNotConfirmed)
	}
	agreed, err := ask("Restore it? Type yes: ")
	if err != nil {
		return fmt.Errorf("%w; no answer came from the terminal, so answer or add --yes: %w", errRestoreNotConfirmed, err)
	}
	if !agreed {
		return errRestoreNotConfirmed
	}
	return nil
}

// restoreBackup checks everything that it can, and asks, before it makes anything.
func restoreBackup(
	ctx context.Context, cfg config.Config, file io.Reader, confirm func(backup.Header) error, logger *slog.Logger,
) error {
	reader, err := readRestoreHeader(ctx, cfg, file)
	if err != nil {
		return err
	}
	target, err := db.NewBackupTarget(cfg.Database, logger)
	if err != nil {
		return err
	}
	if err = target.CheckRestore(ctx); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if err = confirm(reader.Header); err != nil {
		return err
	}
	restore, err := reader.Restore(ctx, target, systemClock{})
	if err != nil {
		return err
	}
	logger.InfoContext(ctx, "backup restored", "backup_created_at", restore.BackupCreatedAt, "restored_at", restore.RestoredAt)
	return nil
}

func readRestoreHeader(ctx context.Context, cfg config.Config, file io.Reader) (*backup.Reader, error) {
	identity, err := backupIdentity(cfg.SecretKey.Bytes())
	if err != nil {
		return nil, err
	}
	latest, err := db.LatestSchemaVersion()
	if err != nil {
		return nil, err
	}
	reader, err := backup.NewReader(ctx, file)
	if err != nil {
		return nil, err
	}
	return reader, reader.CheckRestore(identity, latest)
}
