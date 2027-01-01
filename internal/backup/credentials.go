package backup

import (
	"context"
	"errors"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/secrets"
)

// credentialColumn ends the name of each column with an encrypted credential.
const credentialColumn = "_ciphertext"

// ErrForeignKey is returned when the key opens no stored credential. The file would
// name a key that is of no use for a restore.
var ErrForeignKey = errors.New(
	"BLOOM_SECRET_KEY does not belong to this database: it opens none of the stored credentials")

// countUnreadable returns how many stored credentials belong to another key. An old
// broken one must not prevent a backup, so only a key that opens none is an error.
func countUnreadable(ctx context.Context, snapshot core.BackupSnapshot, keyID string) (int, error) {
	readable, unreadable := 0, 0
	for _, table := range snapshot.Schema().Tables {
		for index, column := range table.Columns {
			if !strings.HasSuffix(column.Name, credentialColumn) {
				continue
			}
			err := snapshot.ReadRecords(ctx, table, func(values []any) error {
				sealed, ok := values[index].([]byte)
				switch {
				case !ok: // There is no credential.
				case secrets.KeyIDOf(sealed) == keyID:
					readable++
				default:
					unreadable++
				}
				return nil
			})
			if err != nil {
				return 0, err
			}
		}
	}
	if readable == 0 && unreadable > 0 {
		return 0, ErrForeignKey
	}
	return unreadable, nil
}
