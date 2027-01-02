//go:build runtime

package runtime_test

import (
	"slices"
	"strconv"
	"strings"

	"github.com/BonzTM/bloom/test/runtime/records"
)

// migrationChanges are the differences that the migrations after b0d19a3 make.
func migrationChanges(before records.Snapshot) []records.Expected {
	newest := 0
	for _, row := range before["goose_db_version"].Rows {
		newest = max(newest, number(row["version_id"]))
	}
	return []records.Expected{{
		Table: "goose_db_version", What: records.NewRow, Reason: "one row for each new migration",
		Only: func(_, row records.Row) bool {
			return number(row["version_id"]) > newest && (text(row["is_applied"]) == "1" || text(row["is_applied"]) == "true")
		},
	}}
}

// importChanges: the older version left an uploaded export that no worker had read.
// It has one watch of its own and two from the history plugin. The database has two
// of them already, and the third one was deleted.
var importChanges = []records.Expected{
	{
		Table: "imports", What: records.Changed, Reason: "the uploaded export is imported", Times: 1,
		Columns: []string{"state", "cursor", "read_count", "duplicate_count", "started_at", "finished_at", "updated_at"},
		Only: func(before, after records.Row) bool {
			return text(before["source"]) == "bloom_export" && text(before["state"]) == "pending" && text(after["state"]) == "completed" &&
				number(after["read_count"]) == 3 && number(after["duplicate_count"]) == 3 &&
				number(after["imported_count"]) == 0 && number(after["skipped_count"]) == 0
		},
	},
	{Table: "import_uploads", What: records.LostRow, Reason: "its file is not needed any more", Times: 1},
}

// workerChanges are the differences that the workers make in their first seconds:
// those for each request that they send, and a few that go on all the time.
func (s *site) workerChanges(before, after records.Snapshot, sent ...int) []records.Expected {
	common := []records.Expected{
		{
			Table: "requests", What: records.Changed, Reason: "a sent request is checked for its arrival again",
			Columns: []string{"last_availability_check_at"},
			Only: func(before, after records.Row) bool {
				return text(before["status"]) == "processing" && isLater(before, after, "last_availability_check_at")
			},
		},
		{
			Table: "notification_outbox", What: records.Changed, Reason: "a message that waited is sent", Times: unsentMessages(before),
			Columns: []string{"status", "attempts", "sent_at", "next_attempt_at", "updated_at", "last_error", "lease_token", "lease_expires_at"},
			Only: func(before, after records.Row) bool {
				return text(before["status"]) == "pending" && text(after["status"]) == "sent" && number(after["attempts"]) >= number(before["attempts"]) &&
					text(after["last_error"]) == "" && text(after["lease_token"]) == ""
			},
		},
		{
			Table: "notification_channels", What: records.Changed, Reason: "the channel has sent that message",
			Columns: []string{"updated_at"}, Only: func(before, after records.Row) bool { return isLater(before, after, "updated_at") },
		},
		{
			Table: "invite_provisioning_failures", What: records.Changed, Reason: "the unfinished signup is tried again, and the media server still refuses",
			Columns: []string{"attempts", "next_attempt_at", "updated_at", "last_error", "lease_token", "lease_expires_at"},
			Only: func(before, after records.Row) bool {
				return number(after["attempts"]) > number(before["attempts"]) && isLater(before, after, "next_attempt_at") &&
					(text(after["last_error"]) == "media server delete_user: unavailable" || after["last_error"] == before["last_error"])
			},
		},
		{
			Table: "watches", What: records.Changed, Reason: "the running watch goes on",
			Columns: []string{"active_seconds", "last_seen_at", "updated_at"},
			Only: func(before, after records.Row) bool {
				played := number(after["active_seconds"]) - number(before["active_seconds"])
				return after["ended_at"] == "NULL" && isLater(before, after, "last_seen_at") &&
					played >= 0 && played <= 120 // It cannot play longer than the check runs.
			},
		},
		{
			Table: "indexer_site_definitions", What: records.Changed, Reason: "the site is compared with the set in use for the first time",
			Columns: []string{"judged_set_id", "update_state", "update_checksum", "update_version", "update_source"},
			Only: func(before, after records.Row) bool {
				return text(before["judged_set_id"]) == "" && text(after["judged_set_id"]) != "" && text(after["update_state"]) == "gone"
			},
		},
	}
	for table, whats := range map[string][]string{
		"calendar_reader": {records.Changed}, "calendar_titles": {records.NewRow, records.Changed, records.LostRow},
		"calendar_dates": {records.NewRow, records.LostRow},
	} {
		for _, what := range whats {
			common = append(common, records.Expected{Table: table, What: what, Reason: "the calendar reads the release dates"})
		}
	}
	common = append(common, records.Expected{
		Table: "trail_steps", What: records.NewRow, Reason: "a request that is sent gets its step",
		Only: func(_, row records.Row) bool { return text(row["step"]) == "sent" },
	}, records.Expected{
		Table: "trail_steps", What: records.NewRow, Reason: "a request that was sent has no download",
		Only: func(_, row records.Row) bool {
			request := find(after["requests"], "id", row["request_id"])
			return text(row["step"]) == "no_download" && request != nil && text(request["status"]) == "processing"
		},
	}, records.Expected{
		Table: "trail_steps", What: records.Changed, Reason: "it still has none", Columns: []string{"last_seen_at"}, Only: goesOn,
	})
	expected := slices.Concat(common, countedChanges(before), downloadChanges(after), waitingChanges(before), interruptedChanges(before), releasedLocks(before))
	for _, number := range sent {
		expected = append(expected, s.sentChanges(after, number)...)
	}
	return expected
}

// countedChanges: versions after b0d19a3 check each connection all the time, and add up
// how long each title was watched.
func countedChanges(before records.Snapshot) []records.Expected {
	return []records.Expected{
		{
			Table: "connection_health", What: records.Changed, Reason: "a connection is checked again, and it answers",
			Columns: []string{"checked_at", "answered_at"},
			Only: func(before, after records.Row) bool {
				return isLater(before, after, "checked_at") && after["answered_at"] == after["checked_at"]
			},
		},
		{
			Table: "alert_watch", What: records.Changed, Reason: "the running version looks for alerts",
			Columns: []string{"holder", "beats"},
			Only:    func(before, after records.Row) bool { return number(after["beats"]) > number(before["beats"]) },
		},
		{
			Table: "library_items", What: records.Changed, Reason: "the running watch goes on, and its title was watched longer",
			Columns: []string{"watch_seconds", "updated_at"},
			Only: func(old, after records.Row) bool {
				watched := number(after["watch_seconds"]) - number(old["watch_seconds"])
				return find(before["watches"], "item_id", old["item_id"], "ended_at", "NULL") != nil && watched >= 0 && watched <= 120
			},
		},
	}
}

// awayClients are the download clients that leaveDownloads leaves without an answer, by kind.
var awayClients = map[string]string{"nzbget": "Away", "qbittorrent": "Away with torrents"}

// downloadChanges: a version with downloads asks their clients all the time. What waits for
// a client that is away is tried again, and is not sent.
func downloadChanges(after records.Snapshot) []records.Expected {
	away := func(id string) bool {
		client := find(after["download_clients"], "id", id)
		return client != nil && awayClients[text(client["kind"])] == text(client["name"])
	}
	return []records.Expected{
		{
			Table: "connection_health", What: records.Changed, Reason: "the client that is away is asked again, and does not answer",
			Columns: []string{"checked_at", "failed_since", "failure"},
			Only: func(before, after records.Row) bool {
				return text(before["kind"]) == "download_client" && away(before["connection_id"]) && isLater(before, after, "checked_at") &&
					text(after["failure"]) != "" && after["answered_at"] == before["answered_at"]
			},
		},
		{
			Table: "downloads", What: records.Changed, Reason: "what waits for that client is tried again, and waits on",
			Columns: []string{"claim_until", "next_try_at", "updated_at"},
			Only: func(before, after records.Row) bool {
				return away(before["client_id"]) && text(before["phase"]) == "waiting" && text(after["phase"]) == "waiting" &&
					after["intent_at"] == "NULL" && isLater(before, after, "claim_until")
			},
		},
		{
			Table: "download_clients", What: records.Changed, Reason: "Bloom looks at the jobs of a client again",
			Columns: []string{"next_look_at", "look_number"},
			Only: func(before, after records.Row) bool {
				return number(after["look_number"]) > number(before["look_number"])
			},
		},
		{
			Table: "downloads", What: records.Changed, Reason: "its job is still there",
			Columns: []string{"look", "looked_at", "look_number", "idle_ms"}, // Nothing comes from a stand-in.
			Only: func(before, after records.Row) bool {
				return text(before["phase"]) == "following" && text(after["phase"]) == "following" &&
					after["job_id"] == before["job_id"] && number(after["look_number"]) > number(before["look_number"]) &&
					number(after["idle_ms"]) >= number(before["idle_ms"])
			},
		},
	}
}

// waitingChanges: each event that waited goes on, and makes one message if it is of
// the kind that the channel wants. Without such an event, neither is expected.
func waitingChanges(before records.Snapshot) []records.Expected {
	waiting, messages := 0, 0
	for _, event := range before["notification_events"].Rows {
		if event["fanned_at"] == "NULL" {
			waiting++
			if text(event["event_type"]) == "created" {
				messages++
			}
		}
	}
	var expected []records.Expected
	if waiting > 0 {
		expected = append(expected, records.Expected{
			Table: "notification_events", What: records.Changed, Reason: "an event from before the stop goes to the channels",
			Columns: []string{"fanned_at"}, Times: waiting,
			Only: func(before, after records.Row) bool {
				return before["fanned_at"] == "NULL" && after["fanned_at"] != "NULL"
			},
		})
	}
	if messages > 0 {
		expected = append(expected, records.Expected{
			Table: "notification_outbox", What: records.NewRow, Reason: "that event becomes a message, and is sent", Times: messages,
			Only: func(_, row records.Row) bool {
				event := find(before["notification_events"], "id", row["event_id"])
				return event != nil && event["fanned_at"] == "NULL" && text(event["event_type"]) == "created" && text(row["status"]) == "sent" &&
					strings.Contains(row["payload_json"], text(event["request_id"])) && strings.Contains(row["payload_json"], text(event["title"]))
			},
		})
	}
	return expected
}

// interruptedChanges: on a slow machine Bloom can take the running watch for
// interrupted. Then it ends the played part where it last saw it, and begins a new
// part of the same watch.
func interruptedChanges(before records.Snapshot) []records.Expected {
	running := func(row records.Row) records.Row {
		watch := find(before["watches"], "id", row["watch_id"])
		if watch == nil || watch["ended_at"] != "NULL" {
			return nil
		}
		return watch
	}
	return []records.Expected{
		{
			Table: "watch_segments", What: records.Changed, Reason: "the played part ends", Columns: []string{"ended_at"},
			Only: func(before, after records.Row) bool {
				watch := running(before)
				return watch != nil && before["ended_at"] == "NULL" && after["ended_at"] == watch["last_seen_at"]
			},
		},
		{
			Table: "watch_segments", What: records.NewRow, Reason: "the next part begins",
			Only: func(_, row records.Row) bool {
				watch := running(row)
				return watch != nil && row["started_at"] > watch["last_seen_at"] && row["ended_at"] == "NULL"
			},
		},
		{
			Table: "watch_positions", What: records.NewRow, Reason: "the next part has a position",
			Only: func(_, row records.Row) bool {
				watch := running(row)
				return watch != nil && row["observed_at"] > watch["last_seen_at"]
			},
		},
	}
}

// releasedLocks: Bloom can be killed while it tries an unfinished signup again. Then
// it leaves the lock of that person, and the next try releases it. Every other lock
// must stay.
func releasedLocks(before records.Snapshot) []records.Expected {
	var expected []records.Expected
	for _, failure := range before["invite_provisioning_failures"].Rows {
		if text(failure["lease_token"]) == "" {
			continue
		}
		expected = append(expected, records.Expected{
			Table: "media_user_locks", What: records.LostRow, Reason: "the interrupted try of a signup is repeated",
			Only: func(lock, _ records.Row) bool {
				return lock["media_server_id"] == failure["media_server_id"] && lock["media_user_id"] == failure["media_user_id"]
			},
		})
	}
	return expected
}

// underWay tells whether a worker holds one of the records, so that half of its
// change is in the snapshot.
func underWay(snapshot records.Snapshot) bool {
	for _, name := range []string{"invite_provisioning_failures", "notification_outbox"} {
		for _, row := range snapshot[name].Rows {
			if row["lease_token"] != "NULL" && text(row["lease_token"]) != "" {
				return true
			}
		}
	}
	return false
}

// unsentMessages returns how many messages wait for their channel.
func unsentMessages(snapshot records.Snapshot) int {
	unsent := 0
	for _, row := range snapshot["notification_outbox"].Rows {
		if text(row["status"]) == "pending" {
			unsent++
		}
	}
	return unsent
}

// ownerGrants are the columns of a role that hold the addedPermissions.
var ownerGrants = []string{"auto_approve_requests", "handle_problem_reports", "make_backups", "manage_downloads", "manage_own_api_keys", "search_releases"}

// switchedOn returns the new columns in which a record of the older version got more
// than an empty value. The comparison of the records ignores new columns, and a
// migration must not turn on for somebody what nobody chose.
func switchedOn(before, after records.Snapshot) []string {
	var found []string
	for name, table := range before {
		for _, column := range after[name].Columns {
			if slices.Contains(table.Columns, column) {
				continue
			}
			for key := range table.Rows {
				row := after[name].Rows[key]
				if name == "roles" && slices.Contains(ownerGrants, column) && text(row["name"]) == "owner" {
					continue // addedPermissions has the reason.
				}
				if name == "download_clients" && column == "stalled_after_minutes" && text(row[column]) == "60" {
					continue // The usual time. It only says when a download is shown as stalled.
				}
				if name == "downloads" && column == "ended_at" && slices.Contains([]string{"finished", "failed", "needs_attention"}, text(row["job_state"])) &&
					!isLater(table.Rows[key], records.Row{"looked_at": row[column]}, "looked_at") {
					continue // The end that was known before. The 14 days must not begin with the upgrade.
				}
				if value := text(row[column]); !slices.Contains([]string{"", "0", "false", "NULL"}, value) {
					found = append(found, name+"."+column+" ["+key+"] = "+value)
				}
			}
		}
	}
	return found
}

// sentChanges are the differences of one approved request that is sent: it has the
// manager of its profile and the item that this manager made, and one event tells
// the person who asked.
func (s *site) sentChanges(after records.Snapshot, tmdbID int) []records.Expected {
	kind, manager := "movie", s.radarr
	if isShow(tmdbID) {
		kind, manager = "series", s.sonarr
	}
	request := find(after["requests"], "provider_id", strconv.Itoa(tmdbID))
	event := find(after["notification_events"], "request_id", request["id"], "event_type", "dispatched")
	expected := []records.Expected{
		{
			Table: "requests", What: records.Changed, Reason: "the approved request is sent", Times: 1,
			Columns: []string{
				"status", "updated_at", "last_availability_check_at", "download_manager_id", "download_manager_item_id",
				"dispatch_quality_profile", "dispatch_root_folder", "dispatch_tags",
			},
			Only: func(before, after records.Row) bool {
				return before["id"] == request["id"] && text(before["status"]) == "approved" && text(before["dispatch_lease_token"]) == "" &&
					text(after["status"]) == "processing" && text(after["download_manager_id"]) == s.managers[kind] &&
					text(after["download_manager_item_id"]) == manager.ItemID(tmdbID) && text(after["dispatch_quality_profile"]) == "7" &&
					text(after["dispatch_root_folder"]) == "/media" && text(after["dispatch_tags"]) == `["3"]`
			},
		},
		{
			Table: "notification_events", What: records.NewRow, Reason: "the sent request makes one event", Times: 1,
			Only: func(_, row records.Row) bool { return event != nil && row["id"] == event["id"] },
		},
		{
			Table: "notification_event_recipients", What: records.NewRow, Reason: "the person who asked follows that event", Times: 1,
			Only: func(_, row records.Row) bool {
				return event != nil && row["event_id"] == event["id"] && text(row["account_id"]) == s.memberID
			},
		},
	}
	if kind == "series" {
		expected = append(expected, records.Expected{
			Table: "request_seasons", What: records.Changed, Reason: "its season goes with it", Columns: []string{"status"}, Times: 1,
			Only: func(before, after records.Row) bool {
				return before["request_id"] == request["id"] && text(before["status"]) == "approved" && text(after["status"]) == "processing"
			},
		})
	}
	return expected
}

// isShow separates the made-up numbers of these checks: 2000, 4000 and 6000 are series.
func isShow(tmdbID int) bool { return tmdbID/1000%2 == 0 }

// find returns the row whose columns have these values, or nil.
func find(table records.Table, pairs ...string) records.Row {
	for _, row := range table.Rows {
		matches := true
		for index := 0; index < len(pairs); index += 2 {
			matches = matches && text(row[pairs[index]]) == text(pairs[index+1])
		}
		if matches {
			return row
		}
	}
	return nil
}

// isLater compares two times of one column. Both databases write them so that the
// order of the text is the order of the time. NULL is before each time.
func isLater(before, after records.Row, column string) bool {
	return after[column] != "NULL" && (before[column] == "NULL" || text(after[column]) > text(before[column]))
}

// text and number read a literal: SQLite writes 1 where PostgreSQL writes '1'.
func text(literal string) string { return strings.Trim(literal, "'") }

func number(literal string) int {
	value, err := strconv.Atoi(text(literal))
	if err != nil {
		return -1
	}
	return value
}
