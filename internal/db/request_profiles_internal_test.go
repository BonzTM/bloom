package db

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestIsForeignKeyErrorCoversEveryPostgresVersion(t *testing.T) {
	for code, want := range map[string]bool{"23503": true, "23001": true, "23505": false, "40001": false} {
		err := fmt.Errorf("delete request profile: %w", &pgconn.PgError{Code: code})
		if got := isForeignKeyError(err); got != want {
			t.Errorf("isForeignKeyError(%s) = %t, want %t", code, got, want)
		}
	}
	if isForeignKeyError(errors.New("other")) || isForeignKeyError(nil) {
		t.Error("an unrelated error counts as a foreign key violation")
	}
}
