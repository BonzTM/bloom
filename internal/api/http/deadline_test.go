package http

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

func TestDeadlineErrorClass(t *testing.T) {
	for name, test := range map[string]struct {
		err    error
		status int
		code   string
	}{
		"out of time":          {fmt.Errorf("list: %w", context.DeadlineExceeded), http.StatusServiceUnavailable, codeUnavailable},
		"client left":          {fmt.Errorf("list: %w", context.Canceled), http.StatusInternalServerError, codeInternal},
		"slow metadata server": {errors.Join(core.ErrMetadataUnreachable, context.DeadlineExceeded), http.StatusBadGateway, codeMetadataProviderFailure},
		"other failure":        {errors.New("no such table"), http.StatusInternalServerError, codeInternal},
	} {
		if status, code := errorClass(test.err); status != test.status || code != test.code {
			t.Errorf("%s = %d %s, want %d %s", name, status, code, test.status, test.code)
		}
	}
}

// The log must still say why a person got no answer.
func TestSlowPasswordCheckIsUnavailableAndLogged(t *testing.T) {
	h := newAuthHarnessConfigured(t, nil, nil, nil, &timedOutIdentity{})
	answer := h.login(t, "alice", "secret-password")
	if envelope := decodeEnvelope(t, answer); answer.Code != http.StatusServiceUnavailable || envelope.Code != codeUnavailable {
		t.Fatalf("sign-in = %d %+v, want 503 %s", answer.Code, envelope, codeUnavailable)
	}
	for _, want := range []string{
		`"level":"ERROR","msg":"request failed"`, `"status":503`, context.DeadlineExceeded.Error(),
		`"request_id":"` + answer.Header().Get("X-Request-ID") + `"`,
	} {
		if !strings.Contains(h.logs.String(), want) {
			t.Errorf("the log lacks %s: %s", want, h.logs.String())
		}
	}
}

type timedOutIdentity struct{}

func (*timedOutIdentity) Authenticate(context.Context, string, string) (core.Account, error) {
	return core.Account{}, fmt.Errorf("check password: %w", context.DeadlineExceeded)
}

func TestSlowSQLiteIsUnavailable(t *testing.T) {
	requireSlowDatabaseUnavailable(t, config.DatabaseConfig{
		Driver: config.DriverSQLite, DSN: "file:" + filepath.Join(t.TempDir(), "bloom.db"),
	}, "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1000000000) SELECT max(i) FROM n")
}

// requireSlowDatabaseUnavailable runs out of time once during a slow query and once
// while it waits for the only connection.
func requireSlowDatabaseUnavailable(t *testing.T, cfg config.DatabaseConfig, slowQuery string) {
	t.Helper()
	cfg.MaxOpenConns, cfg.MaxIdleConns = 1, 1
	pool, err := db.Open(t.Context(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	require := func(name, query string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		_, queryErr := pool.ExecContext(ctx, query)
		if status, code := errorClass(queryErr); status != http.StatusServiceUnavailable || code != codeUnavailable {
			t.Errorf("%s = %d %s for %v, want 503 %s", name, status, code, queryErr, codeUnavailable)
		}
	}
	require("slow query", slowQuery)
	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatalf("take the only connection: %v", err)
	}
	defer func() { _ = conn.Close() }()
	require("no free connection", "SELECT 1")
}
