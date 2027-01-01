package runtime

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

func makeBackup(t *testing.T) []byte {
	t.Helper()
	dsn := prepareAdminDatabase(t)
	setAdminEnvironment(t, dsn)
	createRolelessAccount(t, dsn, "reader")
	var file bytes.Buffer
	if err := Execute(t.Context(), []string{"backup"}, Streams{Log: io.Discard, Output: &file}, CommandInput{}); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

// newDatabase points the environment to a database that does not exist yet.
func newDatabase(t *testing.T) string {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "new.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	setAdminEnvironment(t, dsn)
	return dsn
}

func restoreFile(t *testing.T, file io.Reader, confirm func(string) (bool, error), arguments ...string) (string, error) {
	t.Helper()
	var console bytes.Buffer
	err := Execute(t.Context(), append([]string{"restore"}, arguments...), Streams{Log: io.Discard, Console: &console}, CommandInput{File: file, Confirm: confirm})
	return console.String(), err
}

func TestRestoreBringsAnAccountBack(t *testing.T) {
	file := makeBackup(t)
	dsn := newDatabase(t)
	said, err := restoreFile(t, bytes.NewReader(file), nil, "--yes")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said, "This restores the backup of ") || !strings.Contains(said, "removed or revoked since then comes back") {
		t.Errorf("the command said %q", said)
	}
	pool, err := db.Open(t.Context(), adminDatabaseConfig(dsn), discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pool.Close() }()
	accounts, _, err := db.NewAccountStores(pool, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.GetAccountByUsername(t.Context(), "reader"); err != nil {
		t.Errorf("the account is not there: %v", err)
	}
}

func TestRestoreAsksAPerson(t *testing.T) {
	file := makeBackup(t)
	noTerminal := errors.New("no such device")
	for name, test := range map[string]struct {
		confirm func(string) (bool, error)
		want    error
		says    string
	}{
		"yes":                 {func(string) (bool, error) { return true, nil }, nil, ""},
		"no":                  {func(string) (bool, error) { return false, nil }, errRestoreNotConfirmed, "nothing changed"},
		"a broken terminal":   {func(string) (bool, error) { return false, noTerminal }, noTerminal, "--yes"},
		"nobody can be asked": {nil, errRestoreNotConfirmed, "--yes"},
	} {
		t.Run(name, func(t *testing.T) {
			newDatabase(t)
			_, err := restoreFile(t, bytes.NewReader(file), test.confirm)
			if !errors.Is(err, test.want) || (err != nil && (!strings.Contains(err.Error(), test.says) || ExitCode(err) != 3)) {
				t.Errorf("restore = %v with exit code %d, want %v", err, ExitCode(err), test.want)
			}
		})
	}
}

// A refusal before the restore opens the database creates no file.
func TestRestoreCreatesNoFileBeforeTheAnswer(t *testing.T) {
	file := makeBackup(t)
	for name, prepare := range map[string]func(*testing.T){
		"nobody confirms": func(*testing.T) {},
		"a wrong key":     func(t *testing.T) { t.Helper(); t.Setenv("BLOOM_SECRET_KEY", otherTestSecret) },
	} {
		t.Run(name, func(t *testing.T) {
			dsn := newDatabase(t)
			prepare(t)
			if _, err := restoreFile(t, bytes.NewReader(file), nil); err == nil {
				t.Fatal("the restore was not refused")
			}
			path, _, _ := strings.Cut(strings.TrimPrefix(dsn, "file:"), "?")
			left, err := os.ReadDir(filepath.Dir(path))
			if err != nil || len(left) != 0 {
				t.Errorf("the folder of the database has %v, %v", left, err)
			}
		})
	}
}

// OP-15: each refusal has its own exit code.
func TestRestoreRefusals(t *testing.T) {
	file := makeBackup(t)
	full := prepareAdminDatabase(t)
	createRolelessAccount(t, full, "somebody")
	for name, test := range map[string]struct {
		file      io.Reader
		arguments []string
		prepare   func(*testing.T)
		want      error
		code      int
	}{
		"not empty":       {bytes.NewReader(file), nil, func(t *testing.T) { t.Helper(); setAdminEnvironment(t, full) }, core.ErrRestoreNotEmpty, 4},
		"a wrong key":     {bytes.NewReader(file), nil, func(t *testing.T) { t.Helper(); t.Setenv("BLOOM_SECRET_KEY", otherTestSecret) }, core.ErrRestoreWrongKey, 5},
		"a cut file":      {bytes.NewReader(file[:len(file)-1]), nil, nil, core.ErrRestoreDamaged, 6},
		"no backup":       {strings.NewReader("PK"), nil, nil, core.ErrRestoreDamaged, 6},
		"nothing":         {strings.NewReader(""), nil, nil, core.ErrRestoreDamaged, 6},
		"a terminal":      {nil, nil, nil, nil, 1},
		"an unknown word": {bytes.NewReader(file), []string{"now"}, nil, nil, 1},
	} {
		t.Run(name, func(t *testing.T) {
			newDatabase(t)
			if test.prepare != nil {
				test.prepare(t)
			}
			_, err := restoreFile(t, test.file, nil, append([]string{"--yes"}, test.arguments...)...)
			if err == nil || (test.want != nil && !errors.Is(err, test.want)) || ExitCode(err) != test.code {
				t.Errorf("restore = %v with exit code %d, want %v and %d", err, ExitCode(err), test.want, test.code)
			}
		})
	}
}

func TestExitCodesDiffer(t *testing.T) {
	t.Parallel()
	seen := map[int]bool{0: true, 1: true, 2: true}
	for _, known := range restoreExitCodes {
		if seen[known.code] {
			t.Errorf("the exit code %d has two meanings", known.code)
		}
		seen[known.code] = true
		if !strings.Contains(restoreHelp, string(rune('0'+known.code))+" ") {
			t.Errorf("the help does not explain the exit code %d", known.code)
		}
	}
}
