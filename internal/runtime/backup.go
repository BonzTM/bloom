package runtime

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"

	"golang.org/x/term"

	"github.com/BonzTM/bloom/internal/backup"
	"github.com/BonzTM/bloom/internal/buildinfo"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/secrets"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// BackupCommand is the name of the command that writes a backup to Streams.Output.
const BackupCommand = "backup"

const backupHelp = `Usage: bloom backup > bloom-backup.zip

Writes every record of one moment to standard output. Bloom can go on meanwhile.
The file is complete only if the command ends with exit code 0.

The file has names, email addresses, watch history, sign-in sessions, and password
hashes that anyone can read. Only stored credentials are encrypted. BLOOM_SECRET_KEY
is not in the file. Keep both, in different places.

To restore it, see: bloom restore --help
`

func executeBackup(ctx context.Context, args []string, streams Streams) error {
	help, err := parseFileCommand(flag.NewFlagSet(BackupCommand, flag.ContinueOnError), args, consoleStream(streams), backupHelp)
	if help || err != nil {
		return err
	}
	if streams.Output == nil || isTerminal(streams.Output) {
		return errors.New("backup: standard output is a terminal; write to a file: bloom backup > bloom-backup.zip")
	}
	cfg, err := config.Load(nil)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	return writeBackup(ctx, cfg, streams.Output, telemetry.NewLogger(streams.Log, cfg.Telemetry))
}

// parseFileCommand parses the arguments of a command that works on standard input or
// output. Its help goes to the console.
func parseFileCommand(flags *flag.FlagSet, args []string, console io.Writer, text string) (help bool, err error) {
	flags.SetOutput(console)
	flags.Usage = func() { _, err = io.WriteString(console, text) }
	parseErr := flags.Parse(args)
	switch {
	case errors.Is(parseErr, flag.ErrHelp):
		return true, err
	case parseErr != nil:
		return false, fmt.Errorf("parse %s flags: %w", flags.Name(), parseErr)
	case flags.NArg() != 0:
		return false, fmt.Errorf("%s: unknown argument %q", flags.Name(), flags.Arg(0))
	}
	return false, nil
}

// isTerminal is also true inside a container that has one. It would change the line
// ends in the file.
func isTerminal(out io.Writer) bool {
	file, ok := out.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

func writeBackup(ctx context.Context, cfg config.Config, out io.Writer, logger *slog.Logger) (retErr error) {
	pool, err := db.Open(ctx, cfg.Database, logger)
	if err != nil {
		return fmt.Errorf("backup: open database: %w", err)
	}
	defer closeCommandDatabase(&retErr, pool, logger, BackupCommand)
	maker, err := newBackupMaker(pool, cfg, systemClock{}, logger)
	if err != nil {
		return err
	}
	return maker.WriteBackup(ctx, backup.Interruptible(ctx, out))
}

// backupMaker writes backups for the command and for the API.
type backupMaker struct {
	source   core.BackupSource
	identity backup.Identity
	clock    core.Clock
	logger   *slog.Logger
}

func newBackupMaker(pool *sql.DB, cfg config.Config, clock core.Clock, logger *slog.Logger) (*backupMaker, error) {
	identity, err := backupIdentity(cfg.SecretKey.Bytes())
	if err != nil {
		return nil, err
	}
	source, err := db.NewBackupSource(pool, cfg.Database.Driver, logger)
	if err != nil {
		return nil, err
	}
	return &backupMaker{source: source, identity: identity, clock: clock, logger: logger}, nil
}

// WriteBackup writes one complete backup of one moment.
func (m *backupMaker) WriteBackup(ctx context.Context, out io.Writer) error {
	written, err := backup.Write(ctx, out, m.source, m.clock, m.identity)
	if err != nil {
		return err
	}
	if written.Unreadable > 0 {
		m.logger.WarnContext(ctx, "some stored credentials belong to another BLOOM_SECRET_KEY; "+
			"they are in the backup, and Bloom cannot use them", "unreadable", written.Unreadable)
	}
	m.logger.InfoContext(ctx, "backup written", "records", written.Records)
	return nil
}

// newBackupSchedule returns a schedule only when the operator chose a directory. The
// status says so in any case.
func newBackupSchedule(
	pool *sql.DB, cfg config.Config, maker *backupMaker, clock core.Clock, logger *slog.Logger,
) (*backup.Schedule, *backup.StatusReader, error) {
	store, err := db.NewBackupScheduleStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, fmt.Errorf("build backup schedule store: %w", err)
	}
	enabled := cfg.BackupDirectory != ""
	status, err := backup.NewStatusReader(backup.StatusDependencies{
		Enabled: enabled, Schedule: store, Series: store, Confirm: store, Clock: clock,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("build backup status: %w", err)
	}
	if !enabled {
		return nil, status, nil
	}
	schedule, err := backup.NewSchedule(backup.ScheduleDependencies{
		Directory: cfg.BackupDirectory, Maker: maker, Schedule: store, Series: store, Files: store, Clock: clock, Logger: logger,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("build backup schedule: %w", err)
	}
	return schedule, status, nil
}

func backupIdentity(secret []byte) (backup.Identity, error) {
	installation, err := secrets.DeviceID(secret)
	if err != nil {
		return backup.Identity{}, fmt.Errorf("identify the installation: %w", err)
	}
	cipher, err := secrets.New(secret)
	if err != nil {
		return backup.Identity{}, fmt.Errorf("identify the secret key: %w", err)
	}
	return backup.Identity{
		BloomVersion: buildinfo.Version, Installation: installation, SecretKey: cipher.KeyID(),
	}, nil
}
