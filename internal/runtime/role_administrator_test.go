package runtime

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

type fixedAdministrators struct {
	count int64
	err   error
}

func (f fixedAdministrators) CountRoleAdministrators(context.Context) (int64, error) {
	return f.count, f.err
}

func TestStartupWarnsWhenNobodyCanManageRoles(t *testing.T) {
	for name, test := range map[string]struct {
		counter fixedAdministrators
		want    string
	}{
		"nobody":      {fixedAdministrators{}, "create-admin"},
		"someone":     {fixedAdministrators{count: 1}, ""},
		"no database": {fixedAdministrators{err: errors.New("no such table")}, "no such table"},
	} {
		t.Run(name, func(t *testing.T) {
			var logs strings.Builder
			warnWithoutRoleAdministrator(t.Context(), test.counter, false, slog.New(slog.NewTextHandler(&logs, nil)))
			if test.want == "" && logs.Len() != 0 || !strings.Contains(logs.String(), test.want) {
				t.Fatalf("logs = %q, want %q", logs.String(), test.want)
			}
		})
	}
}
