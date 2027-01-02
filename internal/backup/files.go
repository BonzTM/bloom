package backup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/BonzTM/bloom/internal/core"
)

// filesOfRun works with the files of the series during one run.
//
// The list in the database says what happens next to a file, in a short transaction that
// needs the lease. The work in the directory comes after it, outside every transaction,
// because a directory can hang. So a run that was killed, or that lost its lease, leaves a
// state that the next run finishes:
//
//   - writing: the unfinished file is of no use.
//   - publishing: the unfinished file goes first. Nobody can give it its name after that, so
//     it is then certain whether the file is there.
//   - deleting: the file goes.
//
// A file that cannot be removed stays on the list, and is no reason to make no backup.
type filesOfRun struct {
	deps  ScheduleDependencies
	dir   *directory
	token string
	// leftover is the first reason why a file could not be removed.
	leftover error
}

// maxRemovals bounds how many old files one run tries to remove.
const maxRemovals = 50

// settle looks for the file that was written last, and finishes what killed runs left.
// When that file is missing, the directory can be another one, and nothing may change
// before the operator confirms it. settle returns the file, or nil.
func (f *filesOfRun) settle(ctx context.Context, confirmed bool) (*core.BackupFile, error) {
	files, err := f.deps.Series.BackupFiles(ctx)
	if err != nil {
		return nil, err
	}
	last, err := f.lastComplete(ctx, files, confirmed)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if file.State != core.BackupFileWriting && file.State != core.BackupFilePublishing {
			continue
		}
		published, err := f.recover(ctx, &file)
		if err != nil {
			return nil, err
		}
		if published && (last == nil || file.Number > last.Number) {
			last = &file
		}
	}
	return last, nil
}

// lastComplete forgets missing files only after the operator has confirmed the directory.
func (f *filesOfRun) lastComplete(ctx context.Context, files []core.BackupFile, confirmed bool) (*core.BackupFile, error) {
	for _, file := range files {
		if file.State != core.BackupFileComplete {
			continue
		}
		there, err := f.dir.has(ctx, file)
		switch {
		case there, errors.Is(err, fs.ErrPermission): // It is there, and nobody may read it.
			return &file, nil
		case err != nil:
			return nil, fmt.Errorf("look for the backup %s: %w", file.Name, err)
		case !confirmed:
			return nil, fmt.Errorf("%w: %s", errLastFileMissing, file.Name)
		}
		if err = f.deps.Files.ForgetBackupFile(ctx, f.token, file.Name); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// recover finishes one file, and reports whether it turned out to be published.
func (f *filesOfRun) recover(ctx context.Context, file *core.BackupFile) (bool, error) {
	err := f.dir.remove(ctx, unfinishedName(file.Name))
	there := false
	if err == nil && file.State == core.BackupFilePublishing {
		there, err = f.dir.has(ctx, *file)
	}
	switch {
	case err != nil:
		return false, f.keep(ctx, *file, err)
	case there:
		file.State = core.BackupFileComplete
		return true, f.deps.Files.ChangeBackupFile(ctx, f.token, *file)
	}
	return false, f.deps.Files.ForgetBackupFile(ctx, f.token, file.Name)
}

// keep notes why a file stays. It returns an error only when the run has to end.
func (f *filesOfRun) keep(ctx context.Context, file core.BackupFile, reason error) error {
	if f.leftover == nil {
		f.leftover = reason
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	f.deps.Logger.WarnContext(ctx, "a file of the scheduled backups could not be removed", "file", file.Name, "error", reason)
	return nil
}

// add writes a new backup. After an error, the next run removes what is left.
func (f *filesOfRun) add(ctx context.Context, series string) (*core.BackupFile, error) {
	created := core.NormalizeTime(f.deps.Clock.Now())
	file := core.BackupFile{Name: fileName(created.Format(fileTime), series), CreatedAt: created}
	err := f.deps.Files.AddBackupFile(ctx, f.token, file.Name, created)
	if err != nil {
		return nil, err
	}
	if file.Size, file.Checksum, err = f.dir.write(ctx, file.Name, f.deps.Maker.WriteBackup); err != nil {
		return nil, f.undo(ctx, file, err)
	}
	file.State = core.BackupFilePublishing
	if err = f.deps.Files.ChangeBackupFile(ctx, f.token, file); err != nil {
		return nil, err
	}
	if err = f.dir.publish(ctx, file.Name); err != nil {
		return nil, err
	}
	file.State = core.BackupFileComplete
	return &file, f.deps.Files.ChangeBackupFile(ctx, f.token, file)
}

// undo removes an unfinished file at once, so that a full disk is not full for long. It
// needs no success: the list still has the file.
func (f *filesOfRun) undo(ctx context.Context, file core.BackupFile, reason error) error {
	if err := f.dir.remove(context.WithoutCancel(ctx), unfinishedName(file.Name)); err != nil {
		f.deps.Logger.WarnContext(ctx, "an unfinished backup stays until the next run", "file", file.Name, "error", err)
	}
	return reason
}

// removeOld keeps the files that were written last, whatever their time says, and tries
// the others, also those that an earlier run could not remove.
func (f *filesOfRun) removeOld(ctx context.Context) error {
	files, err := f.deps.Series.BackupFiles(ctx)
	if err != nil {
		return err
	}
	var open []core.BackupFile
	kept := 0
	for _, file := range files {
		switch {
		case file.State == core.BackupFileComplete && kept < keptFiles:
			kept++
			continue
		case file.State == core.BackupFileComplete:
			file.State = core.BackupFileDeleting
			if err = f.deps.Files.ChangeBackupFile(ctx, f.token, file); err != nil {
				return err
			}
		case file.State != core.BackupFileDeleting:
			continue
		}
		open = append(open, file)
	}
	for _, file := range turn(open, files) {
		if err = f.removeOne(ctx, file); err != nil {
			return err
		}
	}
	return nil
}

// turn picks the files for one run. Each run begins where the one before ended, so files
// that stay for long do not keep Bloom from the others.
func turn(open, all []core.BackupFile) []core.BackupFile {
	if len(open) <= maxRemovals {
		return open
	}
	start := int(all[0].Number % int64(len(open)) * maxRemovals % int64(len(open)))
	return append(open[start:len(open):len(open)], open[:start]...)[:maxRemovals]
}

// removeOne leaves a file that a person put in the place of ours.
func (f *filesOfRun) removeOne(ctx context.Context, file core.BackupFile) error {
	there, err := f.dir.has(ctx, file)
	if err == nil && there {
		err = f.dir.remove(ctx, file.Name)
	}
	if err != nil {
		return f.keep(ctx, file, err)
	}
	return f.deps.Files.ForgetBackupFile(ctx, f.token, file.Name)
}
