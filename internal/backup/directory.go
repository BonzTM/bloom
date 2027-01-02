package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"syscall"

	"github.com/BonzTM/bloom/internal/core"
)

var errLastFileMissing = errors.New("the newest backup is not in the directory, so it can be another one than before")

// Folder is an open directory. *os.Root satisfies it, and follows no link that leads out.
// Each call can hang for as long as the volume does not answer.
type Folder interface {
	OpenFile(name string, flag int, mode fs.FileMode) (*os.File, error)
	Open(name string) (*os.File, error)
	Lstat(name string) (fs.FileInfo, error)
	Rename(from, to string) error
	Remove(name string) error
	Close() error
}

func openFolder(path string) (Folder, error) { return os.OpenRoot(path) }

// directory is the one that the operator chose. Each method ends before its next step
// when ctx has ended, so a run that was given up does nothing more once a call returns.
type directory struct{ folder Folder }

// failureOf names the reason that an operator can do something about.
func failureOf(err error) core.BackupFailure {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return core.BackupTimedOut
	case errors.Is(err, errLastFileMissing):
		return core.BackupLastFileMissing
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return core.BackupDirectoryMissing
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		return core.BackupDirectoryNotWritable
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return core.BackupDirectoryFull
	default:
		return core.BackupFailed
	}
}

func fileName(at, series string) string { return "bloom-backup-" + at + "-" + series + ".zip" }

func unfinishedName(name string) string { return "." + name + ".partial" }

// write makes the unfinished file, and reads all of it back from the disk. It returns the
// size and the checksum.
func (d *directory) write(ctx context.Context, name string, backup func(context.Context, io.Writer) error) (int64, string, error) {
	file, err := d.folder.OpenFile(unfinishedName(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, "", fmt.Errorf("make a file for the backup: %w", err)
	}
	// The snapshot of the database ends with ctx, also while a write hangs.
	err = errors.Join(backup(ctx, Interruptible(ctx, file)), ctx.Err())
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close(), ctx.Err()); err != nil {
		return 0, "", err
	}
	size, checksum, err := d.readBack(ctx, unfinishedName(name))
	if err != nil {
		return 0, "", fmt.Errorf("read the backup back: %w", err)
	}
	return size, checksum, nil
}

func (d *directory) readBack(ctx context.Context, name string) (_ int64, _ string, err error) {
	file, err := d.folder.Open(name)
	if err != nil {
		return 0, "", err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return 0, "", err
	}
	reader, err := NewReader(ctx, file)
	if err != nil {
		return 0, "", err
	}
	if err = reader.ReadRecords(ctx, func(context.Context, core.BackupTable, []any) error { return nil }); err != nil {
		return 0, "", err
	}
	return info.Size(), reader.Checksum(), nil
}

// publish gives the file its name. A file of somebody else with this name stays.
func (d *directory) publish(ctx context.Context, name string) error {
	if _, err := d.folder.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(fmt.Errorf("there is a file with the name %s already", name), err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := d.folder.Rename(unfinishedName(name), name); err != nil {
		return fmt.Errorf("give the backup its name: %w", err)
	}
	self, err := d.folder.Open(".")
	if err != nil {
		return fmt.Errorf("write the directory to the disk: %w", err)
	}
	return errors.Join(self.Sync(), self.Close(), ctx.Err())
}

// has reports whether the recorded file is there. It compares the size and the end, where
// the checksum is, and does not read the whole file. A link is not it.
func (d *directory) has(ctx context.Context, recorded core.BackupFile) (_ bool, err error) {
	info, err := d.folder.Lstat(recorded.Name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, ctx.Err()
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() != recorded.Size || recorded.Size < sealSize {
		return false, errors.Join(err, ctx.Err())
	}
	file, err := d.folder.Open(recorded.Name)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	last := make([]byte, sealSize)
	if _, err = file.ReadAt(last, recorded.Size-sealSize); err != nil {
		return false, err
	}
	return string(last) == recorded.Checksum, ctx.Err()
}

// remove also succeeds when the file is gone.
func (d *directory) remove(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := d.folder.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", name, err)
	}
	return ctx.Err()
}
