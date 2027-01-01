package runtime

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/backup"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/secrets"
)

func TestBackupWritesOnlyTheFileToItsOutput(t *testing.T) {
	dsn := prepareAdminDatabase(t)
	setAdminEnvironment(t, dsn)
	account := createRolelessAccount(t, dsn, "reader")
	var file, logs bytes.Buffer
	streams := Streams{Log: &logs, Audit: &logs, Console: &logs, Output: &file}
	if err := Execute(t.Context(), []string{"backup"}, streams, CommandInput{}); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(file.Bytes()), int64(file.Len()))
	if err != nil {
		t.Fatalf("the output is not one zip: %v", err)
	}
	var header backup.Header
	if err = json.Unmarshal(readEntry(t, archive, backup.HeaderEntry), &header); err != nil {
		t.Fatal(err)
	}
	cipher, err := secrets.New([]byte(adminTestSecret))
	if err != nil {
		t.Fatal(err)
	}
	if header.SecretKey != cipher.KeyID() || header.Installation == "" || header.Installation == header.SecretKey || header.Version == 0 {
		t.Errorf("header = %+v", header)
	}
	if records := readEntry(t, archive, backup.RecordsEntry("accounts")); !bytes.Contains(records, []byte(account.ID)) {
		t.Errorf("accounts = %s, want %s", records, account.ID)
	}
	for _, entry := range archive.File {
		if bytes.Contains(readEntry(t, archive, entry.Name), []byte(adminTestSecret)) {
			t.Errorf("%s has the secret key", entry.Name)
		}
	}
	if !strings.Contains(logs.String(), `"msg":"backup written"`) {
		t.Errorf("log = %s", logs.String())
	}
}

func readEntry(t *testing.T, archive *zip.Reader, name string) []byte {
	t.Helper()
	file, err := archive.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(file)
	if err = errors.Join(err, file.Close()); err != nil {
		t.Fatal(err)
	}
	return content
}

func TestBackupRefusals(t *testing.T) {
	setAdminEnvironment(t, prepareAdminDatabase(t))
	terminal, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = terminal.Close() })
	stopped, stop := context.WithCancel(t.Context())
	stop()
	for name, test := range map[string]struct {
		ctx  context.Context //nolint:containedctx // One case needs a context that has ended.
		args []string
		out  io.Writer
		want string
	}{
		"a terminal":          {t.Context(), nil, terminal, "standard output is a terminal"},
		"no output":           {t.Context(), nil, nil, "standard output is a terminal"},
		"an unknown flag":     {t.Context(), []string{"--all"}, io.Discard, "parse backup flags"},
		"an unknown argument": {t.Context(), []string{"file.zip"}, io.Discard, `unknown argument "file.zip"`},
		"an interrupt":        {stopped, nil, io.Discard, context.Canceled.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			streams := Streams{Log: io.Discard, Audit: io.Discard, Console: io.Discard, Output: test.out}
			err := Execute(test.ctx, append([]string{"backup"}, test.args...), streams, CommandInput{})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("backup = %v, want %q", err, test.want)
			}
		})
	}
}

func TestBackupHelpSaysThatRestoreIsMissing(t *testing.T) {
	var console, file bytes.Buffer
	err := Execute(t.Context(), []string{"backup", "--help"}, Streams{Console: &console, Output: &file}, CommandInput{})
	if err != nil || file.Len() != 0 {
		t.Fatalf("help = %v, %d bytes in the output", err, file.Len())
	}
	for _, want := range []string{"cannot restore the file yet", "password", "BLOOM_SECRET_KEY"} {
		if !strings.Contains(console.String(), want) {
			t.Errorf("the help does not say %q", want)
		}
	}
}

func TestBackupNeedsADatabaseOfBloom(t *testing.T) {
	dsn := "file:" + t.TempDir() + "/empty.db"
	setAdminEnvironment(t, dsn)
	pool, err := db.Open(t.Context(), adminDatabaseConfig(dsn), discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(db.MigrateDownAll(t.Context(), pool, config.DriverSQLite), pool.Close()); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	err = Execute(t.Context(), []string{"backup"}, Streams{Log: io.Discard, Output: &file}, CommandInput{})
	if err == nil || file.Len() != 0 {
		t.Fatalf("backup of an empty database = %v with %d bytes", err, file.Len())
	}
}
