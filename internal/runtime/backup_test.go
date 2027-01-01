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
	"time"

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

// Nobody reads the pipe, so a write waits for ever. An interrupt must end it, and the
// file must not be complete when somebody reads it later.
func TestBackupStopsWhileNobodyReads(t *testing.T) {
	setAdminEnvironment(t, prepareAdminDatabase(t))
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	full := make([]byte, 1<<20)
	if err = writer.SetWriteDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err = writer.Write(full); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("fill the pipe: %v", err)
	}
	if err = writer.SetWriteDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	ctx, interrupt := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- Execute(ctx, []string{"backup"}, Streams{Log: io.Discard, Output: writer}, CommandInput{})
	}()
	time.Sleep(500 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("the backup ended before the interrupt: %v", err)
	default:
	}
	interrupt()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the interrupted backup = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the backup still waits 5 seconds after the interrupt")
	}
}

func TestBackupAndForeignCredentials(t *testing.T) {
	for name, test := range map[string]struct {
		keys    []string
		refused bool
		warned  bool
	}{
		"no credential":     {nil, false, false},
		"only its own":      {[]string{adminTestSecret, adminTestSecret}, false, false},
		"one from before":   {[]string{adminTestSecret, otherTestSecret}, false, true},
		"only from another": {[]string{otherTestSecret, otherTestSecret}, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			dsn := prepareAdminDatabase(t)
			setAdminEnvironment(t, dsn)
			storeCredentials(t, dsn, test.keys)
			var file, logs bytes.Buffer
			err := Execute(t.Context(), []string{"backup"}, Streams{Log: &logs, Output: &file}, CommandInput{})
			if refused := err != nil && strings.Contains(err.Error(), "BLOOM_SECRET_KEY"); refused != test.refused || (err != nil) != test.refused {
				t.Errorf("backup = %v, want refused: %t", err, test.refused)
			}
			if test.refused && file.Len() > 0 {
				t.Errorf("the refused backup wrote %d bytes", file.Len())
			}
			if warned := strings.Contains(logs.String(), `"level":"WARN"`) && strings.Contains(logs.String(), `"unreadable":1`); warned != test.warned {
				t.Errorf("warned = %t, want %t: %s", warned, test.warned, logs.String())
			}
		})
	}
}

const otherTestSecret = "another-secret-key-of-an-older-installation"

func storeCredentials(t *testing.T, dsn string, keys []string) {
	t.Helper()
	pool, err := db.Open(t.Context(), adminDatabaseConfig(dsn), discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pool.Close() }()
	for index, key := range keys {
		cipher, err := secrets.New([]byte(key))
		if err != nil {
			t.Fatal(err)
		}
		kind := []string{"tmdb", "omdb"}[index]
		sealed, err := cipher.Encrypt([]byte("credential"), secrets.Context{Purpose: "test", RecordID: kind, Kind: kind, BaseURL: "https://example.org"})
		if err == nil {
			_, err = pool.ExecContext(t.Context(), `INSERT INTO metadata_providers (kind, credential_ciphertext, key_id, created_at, updated_at)
				VALUES ($1, $2, $3, '2026-01-01T00:00:00.000000Z', '2026-01-01T00:00:00.000000Z')`, kind, sealed, cipher.KeyID())
		}
		if err != nil {
			t.Fatal(err)
		}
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
