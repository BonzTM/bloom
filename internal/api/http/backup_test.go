package http

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/backup"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
	"github.com/BonzTM/bloom/internal/testutil"
)

type fakeBackups struct {
	parts []string
	err   error
	begun chan struct{}
	end   chan struct{}
}

func (f *fakeBackups) WriteBackup(ctx context.Context, out io.Writer) error {
	if f.begun != nil {
		close(f.begun)
		<-f.end
	}
	if _, limited := ctx.Deadline(); !limited {
		return errors.New("a download without a limit")
	}
	for _, part := range f.parts {
		if _, err := io.WriteString(out, part); err != nil {
			return err
		}
	}
	return f.err
}

func newBackupServer(backups backupWriter) (*Server, *recordingAudit) {
	audit := &recordingAudit{}
	return &Server{
		logger: slog.New(slog.DiscardHandler), audit: audit, auditFailureMetrics: telemetry.NopMetrics{},
		importTransferTimeout: time.Minute, backups: backups, backupSlot: make(chan struct{}, 1),
		clock: testutil.NewFakeClock(time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)),
	}, audit
}

func assertBackupAudit(t *testing.T, audit *recordingAudit, result telemetry.AuditResult, reason string) {
	t.Helper()
	event := audit.last(t)
	if event.Action != "backup.download" || event.Resource != "backup" || event.Result != result || event.Reason != reason || event.Actor != testRequestAccountID {
		t.Errorf("audit = %+v, want %s with %q", event, result, reason)
	}
}

func TestBackupIsSentAsAFile(t *testing.T) {
	t.Parallel()
	server, audit := newBackupServer(&fakeBackups{parts: []string{"one ", "two"}})
	recorder := httptest.NewRecorder()
	server.handleDownloadBackup(recorder, requestWithAccount(t, http.MethodGet, "/api/v1/backup", "", core.PermissionAdminBackup))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "one two" {
		t.Fatalf("answer = %d %q", recorder.Code, recorder.Body.String())
	}
	for name, want := range map[string]string{
		"Content-Type": "application/zip", "Cache-Control": "no-store",
		"Content-Disposition": `attachment; filename="bloom-backup-2027-01-02T030405Z.zip"`,
	} {
		if got := recorder.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	assertBackupAudit(t, audit, telemetry.AuditSuccess, "downloaded")
}

func TestBackupThatCannotBeginIsAnError(t *testing.T) {
	t.Parallel()
	server, audit := newBackupServer(&fakeBackups{err: errors.New("no table can be read")})
	recorder := httptest.NewRecorder()
	server.handleDownloadBackup(recorder, requestWithAccount(t, http.MethodGet, "/api/v1/backup", "", core.PermissionAdminBackup))
	if recorder.Code != http.StatusInternalServerError || strings.Contains(recorder.Body.String(), "no table") ||
		recorder.Header().Get("Content-Disposition") != "" {
		t.Errorf("answer = %d %v %s", recorder.Code, recorder.Header(), recorder.Body.String())
	}
	assertBackupAudit(t, audit, telemetry.AuditFailure, "failed")
}

// A browser keeps what a complete answer has. So the answer must not look complete.
func TestBackupThatFailsHalfwayBreaksTheConnection(t *testing.T) {
	t.Parallel()
	server, audit := newBackupServer(&fakeBackups{parts: []string{"half"}, err: errors.New("the database is gone")})
	defer func() {
		if ended := recover(); ended != http.ErrAbortHandler { //nolint:errorlint // This is the value of a panic.
			t.Errorf("the handler ended with %v", ended)
		}
		assertBackupAudit(t, audit, telemetry.AuditFailure, "failed")
		if len(server.backupSlot) != 0 {
			t.Error("no later backup can begin")
		}
	}()
	server.handleDownloadBackup(httptest.NewRecorder(), requestWithAccount(t, http.MethodGet, "/api/v1/backup", "", core.PermissionAdminBackup))
}

func TestBackupsGoOneAtATime(t *testing.T) {
	t.Parallel()
	first := &fakeBackups{parts: []string{"first"}, begun: make(chan struct{}), end: make(chan struct{})}
	server, audit := newBackupServer(first)
	done := make(chan *httptest.ResponseRecorder, 1)
	request := requestWithAccount(t, http.MethodGet, "/api/v1/backup", "", core.PermissionAdminBackup)
	go func() {
		recorder := httptest.NewRecorder()
		server.handleDownloadBackup(recorder, request)
		done <- recorder
	}()
	<-first.begun
	second := httptest.NewRecorder()
	server.handleDownloadBackup(second, requestWithAccount(t, http.MethodGet, "/api/v1/backup", "", core.PermissionAdminBackup))
	if second.Code != http.StatusServiceUnavailable || second.Header().Get("Retry-After") == "" {
		t.Errorf("the second one answered %d with %v", second.Code, second.Header())
	}
	assertBackupAudit(t, audit, telemetry.AuditFailure, "overloaded")
	close(first.end)
	if recorder := <-done; recorder.Body.String() != "first" {
		t.Errorf("the first one got %q", recorder.Body.String())
	}
}

// OP-17: admin.settings alone is not enough, and the security log has the refusal.
func TestBackupNeedsItsOwnPermission(t *testing.T) {
	t.Parallel()
	for name, permissions := range map[string][]core.Permission{
		"a member":            {core.PermissionRequestsCreate, core.PermissionStatsReadOwn},
		"only admin.settings": {core.PermissionAdminSettings},
		"everything but that": {core.PermissionAdminSettings, core.PermissionAdminRoles, core.PermissionUsersManage, core.PermissionStatsReadAll},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newAuthHarness(t, nil)
			h.authorization.permissions[testRequestAccountID] = permissions
			cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
			response := h.request(t, http.MethodGet, "/api/v1/backup", "", cookie)
			event := h.audit.last(t)
			if response.Code != http.StatusForbidden || event.Result != telemetry.AuditDenied || event.Resource != auditResourceBackup || event.Permission != "admin.backup" {
				t.Errorf("answer = %d, audit = %+v", response.Code, event)
			}
		})
	}
}

// bigBackups writes a real backup that is larger than what a connection buffers.
type bigBackups struct{}

func (bigBackups) WriteBackup(ctx context.Context, out io.Writer) error {
	_, err := backup.Write(ctx, out, bigBackups{}, testutil.NewFakeClock(time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)), backup.Identity{})
	return err
}

func (b bigBackups) ReadSnapshot(_ context.Context, read func(core.BackupSnapshot) error) error {
	return read(b)
}

func (bigBackups) Schema() core.BackupSchema {
	return core.BackupSchema{Version: 1, Tables: []core.BackupTable{{Name: "parts", Columns: []core.BackupColumn{{Name: "bytes", Kind: core.BackupBytes}}}}}
}

func (bigBackups) ReadRecords(ctx context.Context, _ core.BackupTable, add func([]any) error) error {
	random := rand.NewChaCha8([32]byte{})
	for range 64 {
		part := make([]byte, 1<<20)
		_, err := random.Read(part)
		if err = errors.Join(err, ctx.Err(), add([]any{part})); err != nil {
			return err
		}
	}
	return nil
}

// watchedAnswer knows whether a write is under way. net/http uses the connection itself
// as soon as the handler has ended.
type watchedAnswer struct {
	http.ResponseWriter

	writing atomic.Bool
}

func (a *watchedAnswer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

func (a *watchedAnswer) Write(data []byte) (int, error) {
	a.writing.Store(true)
	defer a.writing.Store(false)
	return a.ResponseWriter.Write(data)
}

// downloadUntil sends one request and reads until the client has enough. It returns when
// the handler has ended.
func downloadUntil(t *testing.T, server *Server, client func(net.Conn)) {
	t.Helper()
	ended := make(chan struct{})
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := &watchedAnswer{ResponseWriter: w}
		defer func() {
			if answer.writing.Load() {
				t.Error("the handler has ended, and a write still uses its answer")
			}
			close(ended)
		}()
		ctx := context.WithValue(r.Context(), accountKey, core.Account{ID: testRequestAccountID, Username: "alice"})
		server.handleDownloadBackup(answer, r.WithContext(context.WithValue(ctx, requestIDKey, "request-1")))
	}))
	defer site.Close()
	connection, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", site.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	if _, err = io.WriteString(connection, "GET /api/v1/backup HTTP/1.1\r\nHost: bloom\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	client(connection)
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the download still runs")
	}
	if len(server.backupSlot) != 0 {
		t.Error("no later backup can begin")
	}
}

func readPart(t *testing.T, connection net.Conn, size int) {
	t.Helper()
	if _, err := io.ReadFull(connection, make([]byte, size)); err != nil {
		t.Error(err)
	}
}

// A person cancels a large download on a slow line, where a write waits most of the time.
// A proxy in between first ends its side of the connection, and closes it a moment later.
func TestBackupEndsWhenTheClientLeaves(t *testing.T) {
	t.Parallel()
	for range 3 {
		server, audit := newBackupServer(bigBackups{})
		downloadUntil(t, server, func(connection net.Conn) {
			readPart(t, connection, 1<<20)
			// The buffers of the connection are full then.
			time.Sleep(700 * time.Millisecond)
			half, ok := connection.(*net.TCPConn)
			if !ok {
				t.Fatalf("the connection is a %T", connection)
			}
			if err := half.CloseWrite(); err != nil {
				t.Error(err)
			}
			time.Sleep(50 * time.Millisecond)
			_ = connection.Close()
		})
		assertBackupAudit(t, audit, telemetry.AuditFailure, "failed")
	}
}

// The connection stays, and takes nothing more.
func TestBackupEndsWhenTheClientStopsReading(t *testing.T) {
	t.Parallel()
	server, audit := newBackupServer(bigBackups{})
	server.importTransferTimeout = time.Second
	downloadUntil(t, server, func(connection net.Conn) { readPart(t, connection, 1<<20) })
	assertBackupAudit(t, audit, telemetry.AuditFailure, "failed")
}

type fakeBackupStatus struct {
	status core.BackupStatus
	err    error
}

func (f fakeBackupStatus) Status(context.Context) (core.BackupStatus, error) { return f.status, nil }

func (f fakeBackupStatus) ConfirmDirectory(context.Context, core.BackupConfirmation) error {
	return f.err
}

func TestBackupScheduleShowsTheLastGoodBackupNextToAFailure(t *testing.T) {
	t.Parallel()
	at := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	server, _ := newBackupServer(nil)
	server.backupStatus = fakeBackupStatus{status: core.BackupStatus{
		Enabled: true, StartedAt: &at, LastGood: &core.GoodBackup{At: at, Size: 42, Missing: true}, Overdue: true,
		Failure: core.BackupLastFileMissing, FailedAt: &at, RetryAt: &at, Confirmation: &core.BackupConfirmation{Series: "series", FailedAt: at},
		Leftovers: 2, LeftoverReason: core.BackupDirectoryNotWritable,
	}}
	recorder := httptest.NewRecorder()
	server.handleBackupSchedule(recorder, requestWithAccount(t, http.MethodGet, "/api/v1/backup/schedule", "", core.PermissionAdminBackup))
	want := `{"enabled":true,"started_at":"2027-01-02T03:04:05Z","last_good":{"at":"2027-01-02T03:04:05Z","bytes":42,"missing":true},"overdue":true,` +
		`"failure":{"reason":"last_file_missing","at":"2027-01-02T03:04:05Z","retry_at":"2027-01-02T03:04:05Z"},"confirmation":{"series":"series","failed_at":"2027-01-02T03:04:05Z"},"leftover_files":{"count":2,"reason":"directory_not_writable"}}`
	if got := strings.TrimSpace(recorder.Body.String()); recorder.Code != http.StatusOK || got != want {
		t.Errorf("answer = %d %s\nwant %s", recorder.Code, got, want)
	}
}

func TestConfirmBackupDirectoryIsInTheSecurityLog(t *testing.T) {
	t.Parallel()
	const seen = `{"series":"series","failed_at":"2027-01-02T03:04:05Z"}`
	for reason, test := range map[string]struct {
		err    error
		code   int
		result telemetry.AuditResult
	}{
		"changed":                  {nil, http.StatusOK, telemetry.AuditSuccess},
		"backup_directory_changed": {core.ErrBackupDirectoryChanged, http.StatusConflict, telemetry.AuditFailure},
		"failed":                   {errors.New("no database"), http.StatusInternalServerError, telemetry.AuditFailure},
	} {
		server, audit := newBackupServer(nil)
		server.maxBodyBytes, server.backupStatus = 1024, fakeBackupStatus{err: test.err}
		recorder := httptest.NewRecorder()
		server.handleConfirmBackupDirectory(recorder, requestWithAccount(t, http.MethodPost, "/api/v1/backup/schedule/confirm-directory", seen, core.PermissionAdminBackup))
		event := audit.last(t)
		if recorder.Code != test.code || event.Action != "backup.confirm_directory" || event.Result != test.result || event.Reason != reason {
			t.Errorf("%s: answer %d %s, audit %+v", reason, recorder.Code, recorder.Body, event)
		}
	}
	for _, body := range []string{"", "{}", `{"series":"series"}`} {
		server, _ := newBackupServer(nil)
		server.maxBodyBytes, server.backupStatus = 1024, fakeBackupStatus{}
		recorder := httptest.NewRecorder()
		server.handleConfirmBackupDirectory(recorder, requestWithAccount(t, http.MethodPost, "/api/v1/backup/schedule/confirm-directory", body, core.PermissionAdminBackup))
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Errorf("a confirmation of %q answers %d", body, recorder.Code)
		}
	}
}
