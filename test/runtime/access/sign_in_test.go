package access

import (
	"strings"
	"testing"

	"github.com/BonzTM/bloom/test/runtime/records"
)

// The rule of OP-9 looks at what happened. So it finds a route that somebody forgot.
func TestOP9EachChangeToSigningInIsFound(t *testing.T) {
	t.Parallel()
	changed := func(table, column string) Result {
		return Result{Status: 200, Found: []records.Difference{{Table: table, Key: "1", What: records.Changed, Column: column, Before: records.Row{column: "'0'"}, After: records.Row{column: "'1'"}}}}
	}
	row := func(what, table string, columns records.Row) Result {
		return Result{Status: 200, Found: []records.Difference{{Table: table, Key: "1", What: what, Before: columns, After: columns}}}
	}
	for name, test := range map[string]struct {
		result Result
		want   string
	}{
		"a session ends":                     {row(records.LostRow, "sessions", nil), "-sessions"},
		"an account is disabled":             {changed("accounts", "disabled"), "~accounts disabled"},
		"a new password":                     {changed("accounts", "password_hash"), "~accounts password_hash"},
		"a new link":                         {row(records.NewRow, "account_media_users", nil), "+account_media_users"},
		"a link is refused":                  {changed("account_media_users", "sign_in_refused_at"), "~account_media_users sign_in_refused_at"},
		"an end date":                        {row(records.NewRow, "media_user_expiries", nil), "+media_user_expiries"},
		"a key goes":                         {row(records.LostRow, "api_keys", nil), "-api_keys"},
		"the sign-in of a server":            {changed("media_servers", "sign_in_enabled"), "~media_servers sign_in_enabled"},
		"a new server that signs people in":  {row(records.NewRow, "media_servers", records.Row{"sign_in_enabled": "1"}), "+media_servers"},
		"a server goes":                      {row(records.LostRow, "media_servers", nil), "-media_servers"},
		"a table that nobody decided about":  {row(records.NewRow, "passkeys", nil), "+passkeys"},
		"a column that nobody decided about": {changed("passkeys", "name"), "~passkeys name"},
		"a person at the media server":       {Result{Status: 201, Calls: []string{"jellyfin POST /Users/New\n{}"}}, "jellyfin POST /Users/New"},
		"a password at the media server":     {Result{Status: 204, Calls: []string{"jellyfin POST /Users/Password?userId=1\n{}"}}, "jellyfin POST /Users/Password?userId=1"},
		"a disabled person":                  {Result{Status: 204, People: []string{"jellyfin: disabled"}}, "jellyfin: disabled"},

		"an ordinary policy":   {Result{Status: 204, Calls: []string{"jellyfin POST /Users/1/Policy\n{}"}}, ""},
		"a new server":         {row(records.NewRow, "media_servers", records.Row{"sign_in_enabled": "false"}), ""},
		"the text of a server": {changed("media_servers", "signup_help"), ""},
		"a role":               {row(records.NewRow, "account_roles", nil), ""},
		"an invite":            {row(records.NewRow, "invites", nil), ""},
	} {
		if test.result.Status == 200 || test.result.Status == 201 {
			test.result.Body = []byte(`{}`)
		}
		err := KeyLeavesSignInAlone("owner", "PUT /a", observe(t, test.result))
		if found := err != nil; found != (test.want != "") || found && !strings.HasSuffix(err.Error(), ": "+test.want) {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
	}
}
