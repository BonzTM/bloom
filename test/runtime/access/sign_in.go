package access

import (
	"fmt"
	"slices"
	"strings"

	"github.com/BonzTM/bloom/test/runtime/records"
)

// what a key may change in a table. Everything else is a change to how or whether
// somebody signs in (ADR 0017), until somebody decides that it is not and adds it here.
// So a new table or column fails the check as soon as a key changes it.
type keyMay struct {
	rows    string   // "+" for new ones, "-" for lost ones.
	columns []string // Nothing means each column.
}

var anything = keyMay{rows: "+-"}

var keyMayChange = map[string]keyMay{
	"account_contacts":                   anything,
	"account_email_confirmations":        anything,
	"account_notification_preferences":   anything,
	"account_request_quotas":             anything,
	"account_roles":                      anything, // The owner of Bloom allows it: ADR 0017.
	"blocked_releases":                   anything,
	"backup_schedule":                    {columns: []string{"confirmed", "retry_at"}},
	"deleted_watches":                    anything,
	"download_clients":                   anything,
	"downloads":                          anything,
	"download_managers":                  anything,
	"definition_sets":                    anything,
	"definition_source":                  anything,
	"definitions":                        anything,
	"imports":                            anything,
	"indexer_helper":                     anything,
	"indexer_sites":                      anything,
	"indexer_site_uses":                  anything,
	"release_results":                    anything,
	"release_search_sites":               anything,
	"release_searches":                   anything,
	"invite_provisioning_failures":       anything,
	"invites":                            anything,
	"library_items":                      anything,
	"library_syncs":                      anything,
	"library_title_records":              anything,
	"media_server_exclusions":            anything,
	"media_servers":                      {rows: "+", columns: []string{"public_url", "signup_help", "updated_at"}},
	"metadata_providers":                 anything,
	"module_switches":                    anything,
	"notification_channel_subscriptions": anything,
	"notification_channels":              anything,
	"notification_event_recipients":      anything,
	"notification_events":                anything,
	"notification_messages":              anything,
	"notification_outbox":                anything,
	"problem_report_comments":            anything,
	"problem_reports":                    anything,
	"request_profile_tags":               anything,
	"request_profiles":                   anything,
	"requests":                           anything,
	"role_permissions":                   anything,
	"role_request_quotas":                anything,
	"roles":                              anything,
	"title_availability_subscriptions":   anything,
	"title_subscription_kinds":           anything,
	"trail_steps":                        anything,
	"watches":                            anything,
}

// signInChanges returns what a call did to the ways in which people sign in. people has
// the changes of who can sign in at a media server.
func signInChanges(result Result) []string {
	changes := slices.Clone(result.People)
	for _, d := range result.Found {
		may, known := keyMayChange[d.Table]
		switch {
		case d.What == records.NewRow && (!strings.Contains(may.rows, "+") || plain(d.After["sign_in_enabled"]) == "1"):
			changes = append(changes, "+"+d.Table)
		case d.What == records.LostRow && !strings.Contains(may.rows, "-"):
			changes = append(changes, "-"+d.Table)
		case d.What == records.Changed && (!known || may.columns != nil && !slices.Contains(may.columns, d.Column)):
			changes = append(changes, "~"+d.Table+" "+d.Column)
		}
	}
	for _, call := range result.Calls {
		target, _, _ := strings.Cut(call, "\n")
		if _, path, found := strings.Cut(target, " /Users/"); found && !strings.HasSuffix(path, "/Policy") {
			changes = append(changes, target) // A new or removed person, or a password.
		}
	}
	slices.Sort(changes)
	return slices.Compact(changes)
}

// KeyLeavesSignInAlone is the rule of OP-9 for what a call with a key really did. It does
// not ask how anybody classified the route.
func KeyLeavesSignInAlone(person, route string, byKey Outcome) error {
	if len(byKey.SignIn) == 0 {
		return nil
	}
	return fmt.Errorf("%s as %s: a key gets %s and changes how or whether somebody signs in, want 403 session_required and no change: %s",
		route, person, byKey.Decision, strings.Join(byKey.SignIn, ", "))
}
