//go:build runtime

package runtime_test

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/access"
	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// matrixPeople call every route, in this order. An approver is a member who can
// also decide about requests. Bloom has no such role, so the check makes one.
// "almost owner" has every permission but stats.read.all: one route asks for two
// permissions, and nobody else has only the first. "other" owns the foreign records.
var matrixPeople = []string{visitor, "nobody", "member", "approver", "almost owner", "owner"}

const (
	visitor = "visitor"
	other   = "other"
	// higher holds every permission, and a deputy all but one. Both only meet in calls
	// about the account of higher.
	higher, deputy = "higher", "deputy"
)

// way is one way of signing in. It gives the header that a person sends.
type way struct {
	name   string
	header string
	value  func(ctx context.Context, s *matrixSite, person string) (string, error)
}

// ways are compared with each other. access.permitted has their differences on purpose.
var ways = []way{{"session", "Cookie", func(ctx context.Context, s *matrixSite, person string) (string, error) {
	client, err := s.bloom.SignIn(ctx, username(person), memberPassword)
	return client.Cookie(), err
}}, {"key", "X-Api-Key", func(_ context.Context, s *matrixSite, person string) (string, error) {
	return s.own[person]["key itself"], nil
}}}

// matrixSite is an installation in which each person has one record of each kind.
type matrixSite struct {
	*site
	// shared and own have the identifier of each record by its name. own has the
	// records of each person.
	shared map[string]string
	own    map[string]map[string]string
	known  access.Known // What the database has before each call.
	// clients has one for each person and way, in the order of ways.
	clients  map[string][]*harness.Client
	records  *records.Database
	start    records.Snapshot
	restore  func()
	matrix   access.Matrix
	expected access.Matrix
	// spare is a media server that nothing depends on, so that one can be deleted.
	spare *standin.Jellyfin
	// enabled tells for each person of each media server whether they can sign in.
	enabled map[string]map[string]bool
	// removable has accounts without records, by owner: Bloom keeps the others.
	removable map[string]string
	heard     map[string]int // The number of known calls of each stand-in.
	log       *bufio.Reader  // The log of Bloom, after the last request.
}

// quietSettings let no worker begin by itself during the check. A worker that a
// change wakes still runs.
var quietSettings = []string{
	"BLOOM_LOG_LEVEL=debug", "BLOOM_PLAYBACK_POLL_ACTIVE=60s", "BLOOM_PLAYBACK_POLL_IDLE=10m", "BLOOM_IMPORT_WORKER_INTERVAL=1h",
	"BLOOM_LIBRARY_SYNC_INTERVAL=24h", "BLOOM_INVITE_RECONCILE_INTERVAL=1h", "BLOOM_REQUEST_AVAILABILITY_INTERVAL=24h",
	"BLOOM_NOTIFY_WORKER_INTERVAL=1h",
	backupDirectory,
}

// backupDirectory turns the schedule on. See waitingBackup.
const backupDirectory = "BLOOM_BACKUP_DIR=/nobody-makes-this-directory"

// fillSettings keep the watch that runs open on a slow machine. Bloom ends a watch as
// forgotten when a save comes too late and the last one is older than three polls. The
// next poll opens it again. With a poll each second, that can happen at any time.
var fillSettings = []string{"BLOOM_PLAYBACK_POLL_ACTIVE=60s", "BLOOM_PLAYBACK_POLL_IDLE=10m"}

// forgetChecks: a pass that looks for the titles of sent requests comes every 30 seconds
// until it finds one. So it depends on the speed of the machine which requests have the
// time of a check. No setting stops it.
const forgetChecks = "UPDATE requests SET last_availability_check_at = NULL"

func username(person string) string { return "person-" + strings.ReplaceAll(person, " ", "-") }

// fillMatrix makes the records, starts Bloom again without regular work, and
// remembers the database and the stand-ins as they are then.
func (s *matrixSite) fillMatrix(ctx context.Context, t *testing.T) {
	t.Helper()
	s.fillShared(ctx, t)
	everybody := append(slices.Clone(matrixPeople[1:]), other, higher, deputy)
	for index, person := range everybody {
		s.own[person] = s.fillPerson(ctx, t, person, index)
		s.addAskedDownload(ctx, t, person, index)
	}
	s.giveRoles(ctx, t)
	for _, person := range everybody {
		for _, way := range ways {
			value, err := way.value(ctx, s, person)
			if err != nil {
				t.Fatal(err)
			}
			s.clients[person] = append(s.clients[person], s.bloom.Holder(way.header, value))
			if _, token, isSession := strings.Cut(value, "bloom_session="); isSession {
				s.own[person]["current session"] = storedToken(token)
			}
		}
	}
	s.checkPermissions(ctx, t)
	for range ways {
		s.clients[visitor] = append(s.clients[visitor], s.bloom.Holder("", ""))
	}
	s.startQuietly(ctx, t)
}

// checkPermissions: the rules of the matrix count on what each person may do.
func (s *matrixSite) checkPermissions(ctx context.Context, t *testing.T) {
	t.Helper()
	for person, want := range access.People {
		var me struct{ Permissions []string }
		if err := s.clients[person][0].Expect(ctx, http.StatusOK, "permissions-"+username(person), http.MethodGet, "/auth/me", nil, &me); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(slices.Sorted(slices.Values(me.Permissions)), slices.Sorted(slices.Values(want))) {
			t.Fatalf("%s has the permissions %q, and the rules count on %q", person, me.Permissions, want)
		}
	}
}

// firstPasses gives each worker that begins at the start something to do, so that the
// check can wait for its first pass. The next one comes an hour later or more. The
// watch that still runs goes away: with it, Bloom would look for sessions each minute.
var firstPasses = []string{
	"DELETE FROM watches WHERE ended_at IS NULL",
	"UPDATE imports SET state = 'pending', finished_at = NULL",
	forgetChecks,
}

// openAlert is an alert of a kind that Bloom does not know, so it stays as it is. The
// channel that got its first message wants alerts, as it must.
var openAlert = []string{
	"UPDATE notification_channels SET health_alerts = TRUE WHERE name = 'Stand-in'",
	`INSERT INTO alerts (id, kind, subject, name, reason, since, opened_at, quiet, counted_ms)
		SELECT '00000000-0000-4000-8000-0000000000dd', 'of_a_later_version', '', 'A service', 'unreachable', '2026-03-04T05:06:07.000000Z', '2026-03-04T05:06:07.000000Z', problem_reports, 0
		FROM notification_channels WHERE name = 'Stand-in'`,
	`INSERT INTO alert_channels (alert_id, channel_id, message_id)
		SELECT '00000000-0000-4000-8000-0000000000dd', id, id FROM notification_channels WHERE name = 'Stand-in'`,
}

// waitingBackup is a schedule that waits until somebody confirms the directory. Another
// process holds its lease, so no backup begins during the check.
func waitingBackup() []string {
	lease := time.Now().UTC().Add(50 * time.Minute).Format("2006-01-02T15:04:05.000000Z")
	return []string{
		`INSERT INTO backup_schedule (id, series, lease_token, lease_expires_at, last_good_at, last_good_size, failure, failed_at, retry_at,
			leftovers, leftover_reason, handled_restores)
			VALUES (1, '0123456789abcdef0123456789abcdef', 'another process', '` + lease + `', '2026-03-03T05:06:07.000000Z', 42, 'last_file_missing',
			'2026-03-04T05:06:07.000000Z', '2026-03-04T06:06:07.000000Z', 1, 'failed', (SELECT count(*) FROM restores))`,
	}
}

// startQuietly starts Bloom, waits for the first pass of each worker, and brings back
// the records from before it.
func (s *matrixSite) startQuietly(ctx context.Context, t *testing.T) {
	t.Helper()
	// A stop during a delivery leaves the message claimed for longer than settled waits. A
	// stop during a search ends it without its results.
	s.wait(ctx, t, shortPass, "every message is sent and every search ended", func(ctx context.Context) error {
		snapshot := s.snapshot(ctx, t)
		if unsent := unsentMessages(snapshot); unsent > 0 {
			return fmt.Errorf("%d messages wait", unsent)
		}
		return noSearchRuns(snapshot)
	})
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	s.reportBackup(ctx, t)
	s.jellyfin.Stop("matrix-tv")
	if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, forgetChecks); err != nil {
		t.Fatal(err)
	}
	full := s.stoppedSnapshot(ctx, t)
	if err := s.checkFilled(full); err != nil {
		t.Fatal(err)
	}
	var err error
	if s.records, err = records.Open(s.database.Driver, s.database.DSN); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeIt(t, s.records.Close) })
	for _, statement := range firstPasses {
		if changed, execErr := records.Exec(ctx, s.database.Driver, s.database.DSN, statement); execErr != nil || changed == 0 {
			t.Fatalf("%s changed %d records (%v)", statement, changed, execErr)
		}
	}
	// The calendar reads every title in its first pass, also when a stop left its lease.
	for _, table := range []string{"calendar_reader", "calendar_titles"} {
		if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "DELETE FROM "+table); err != nil {
			t.Fatal(err)
		}
	}
	asked := len(s.jellyfin.Calls(http.MethodGet, "/Sessions"))
	if err := s.bloom.Start(ctx, *binary, quietSettings...); err != nil {
		t.Fatal(err)
	}
	s.wait(ctx, t, shortPass, "each worker ends its first pass", func(context.Context) error {
		now := s.read(ctx, t)
		if len(s.jellyfin.Calls(http.MethodGet, "/Sessions")) == asked || find(now["imports"], "state", "completed") == nil ||
			find(now["library_syncs"], "media_server_id", s.shared["spare server"], "state", "completed") == nil ||
			find(now["requests"], "status", "processing", "last_availability_check_at", "NULL") != nil ||
			len(now["calendar_titles"].Rows) == 0 || !calendarAtRest(now) {
			return errors.New("a worker did nothing yet")
		}
		return nil
	})
	// The first look at the new server and at the release dates is part of the start, so it stays.
	changes := slices.DeleteFunc(records.Compare(full, s.settled(ctx, t)), func(d records.Difference) bool {
		return strings.HasPrefix(d.Table, "library_") || strings.HasPrefix(d.Table, "calendar_")
	})
	if err := s.records.Undo(ctx, full, changes); err != nil {
		t.Fatal(err)
	}
	s.jellyfin.Play(s.shared["viewer"], "matrix-tv", s.shared["item"])
	s.followLog(t)
	var pending struct{ ID string }
	s.do(ctx, t, http.StatusCreated, "pending-import", http.MethodPost, "/imports",
		object{"media_server_id": s.shared["spare server"], "source": "playback_reporting"}, &pending)
	s.securityLog(t)
	s.shared["import"] = pending.ID
	s.start = s.settled(ctx, t)
	s.known = access.NewKnown(s.start)
	s.enabled = s.canSignIn()
	people, movies, series := s.jellyfin.Save(), s.radarr.Save(), s.sonarr.Save()
	s.restore = func() { people(); movies(); series() }
}

// reportBackup makes the records of the alerts and of the schedule, and lets Bloom tell
// the channel about the waiting backup. Otherwise the alert opens during some call. Bloom
// is stopped before and after it. A quiet Bloom would send the message after an hour.
func (s *matrixSite) reportBackup(ctx context.Context, t *testing.T) {
	t.Helper()
	for _, statement := range slices.Concat(openAlert, waitingBackup()) {
		if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.bloom.Start(ctx, *binary, append([]string{backupDirectory}, fillSettings...)...); err != nil {
		t.Fatal(err)
	}
	s.wait(ctx, t, shortPass, "the channel hears about the waiting backup", func(ctx context.Context) error {
		now := s.snapshot(ctx, t)
		alert := find(now["alerts"], "kind", "backup_fails")
		if alert == nil || alert["opened_at"] == "NULL" {
			return errors.New("the alert is not open")
		}
		told := find(now["alert_channels"], "alert_id", text(alert["id"]))
		if told == nil || find(now["notification_messages"], "id", text(told["message_id"]), "status", "sent") == nil {
			return errors.New("its message is not sent")
		}
		return unfinished(now)
	})
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
}

// checkFilled: the two watches are what their names say, and each person has one sent
// request. Otherwise the matrix would compare something else, and not say so.
func (s *matrixSite) checkFilled(full records.Snapshot) error {
	watches, sent := full["watches"], 0
	if find(watches, "id", s.shared["watch"], "state", "stopped") == nil || find(watches, "id", s.shared["open watch"], "ended_at", "NULL") == nil ||
		len(watches.Rows) != 2 {
		return fmt.Errorf("the watches are %v, want the imported one that ended and one that runs", watches.Rows)
	}
	for _, request := range full["requests"].Rows {
		if text(request["status"]) == "processing" {
			sent++
		}
	}
	if sent != len(s.own) {
		return fmt.Errorf("%d requests are sent, want one of each of the %d people", sent, len(s.own))
	}
	return nil
}

// calendarAtRest tells whether the worker of the calendar has ended its pass.
func calendarAtRest(snapshot records.Snapshot) bool {
	rows := snapshot["calendar_reader"].Rows
	return len(rows) == 1 && !slices.ContainsFunc(slices.Collect(maps.Values(rows)), func(row records.Row) bool { return text(row["lease_token"]) != "" })
}

// followLog begins at the end of the log, when no request is under way.
func (s *matrixSite) followLog(t *testing.T) {
	t.Helper()
	file, err := os.Open(filepath.Join(s.evidence, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeIt(t, file.Close) })
	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	s.log = bufio.NewReader(file)
}

// fillShared makes the records that belong to nobody.
func (s *matrixSite) fillShared(ctx context.Context, t *testing.T) {
	t.Helper()
	s.shared = s.fillLibrary(ctx, t)
	maps.Copy(s.shared, map[string]string{
		"calendar day": inDays(20),
		"server":       s.serverID, "profile": s.profiles["movie"], "series profile": s.profiles["series"],
		"manager": s.managers["movie"], "series manager": s.managers["series"],
		"channel": s.firstID(ctx, t, "/notification-channels"),
		"helper":  s.helper.URL, "indexer": s.indexer.URL, "indexer key": standin.IndexerKey, "download clients": s.downloadClients.URL, "client key": standin.ClientKey, "jellyfin": s.jellyfin.URL, "radarr": s.radarr.URL, "webhook": s.webhook.URL, "identity provider": s.identity.URL,
		"next year": time.Now().AddDate(1, 0, 0).UTC().Format(time.RFC3339),
		// Nobody may see these. They have names, so that an answer with one is noticed.
		"jellyfin key": standin.JellyfinKey, "manager key": standin.ManagerKey, "tmdb key": standin.TMDBToken, "omdb key": "omdbstandinkey",
		"password": memberPassword, "media password": standin.JellyfinPassword, "channel secret": "stand-in-webhook-secret",
	})
	s.fillInviting(ctx, t)
	s.fillSpares(ctx, t)
	// Everybody makes keys and a search while they hold this role. giveRoles takes it back,
	// and the keys and the searches stay.
	var keys struct{ ID string }
	s.do(ctx, t, http.StatusCreated, "keys-role", http.MethodPost, "/roles", object{"name": "matrix keys", "permissions": []string{"api_keys.manage.own", "releases.search", "downloads.manage"}}, &keys)
	s.shared["keys role"] = keys.ID
	s.do(ctx, t, http.StatusOK, "matrix-sign-in", http.MethodPut, "/media-servers/"+s.serverID+"/sign-in", object{"enabled": true, "match_usernames": false}, nil)
	s.do(ctx, t, http.StatusOK, "matrix-help", http.MethodPut, "/media-servers/"+s.serverID+"/signup-help", object{"text": "How to begin"}, nil)
	s.do(ctx, t, http.StatusOK, "matrix-omdb", http.MethodPut, "/metadata/providers/omdb/key", object{"api_key": s.shared["omdb key"]}, nil)
	s.addMailChannel(ctx, t, s.mail)
	s.shared["definitions"] = s.definitionArchive(t)
	s.switchModule(ctx, t, "indexers", true)
	// It is off, so no search asks it, and the set in use is the other one again.
	s.uploadTrackers(ctx, t)
	s.shared["defined site"] = s.addTracker(ctx, t, "Defined site").ID
	s.do(ctx, t, http.StatusOK, "matrix-tracker-off", http.MethodPut, "/indexers/sites/"+s.shared["defined site"]+"/enabled", object{"enabled": false}, nil)
	s.uploadDefinitions(ctx, t)
	now := s.snapshot(ctx, t)["definitions"]
	s.shared["tracker set"] = text(find(now, "site_id", standin.TrackerID)["set_id"])
	s.shared["definition set"] = text(find(now, "site_id", "api")["set_id"])
	s.shared["indexer site"], s.shared["spare indexer site"] = s.addIndexer(ctx, t, "Matrix site").ID, s.addIndexer(ctx, t, "Spare site").ID
	s.helperSaved(ctx, t, s.helper.URL)
	s.switchModule(ctx, t, "downloaders", true)
	s.shared["download client"], s.shared["spare download client"] = s.addClient(ctx, t, "Matrix client").ID, s.addClient(ctx, t, "Spare client").ID
	s.addDownloads(ctx, t)
}

// addMailChannel lets Bloom send mails to the stand-in.
func (s *site) addMailChannel(ctx context.Context, t *testing.T, mail *standin.Mail) {
	t.Helper()
	s.do(ctx, t, http.StatusCreated, "mail-channel", http.MethodPost, "/notification-channels", object{
		"kind": "email", "name": "Mail", "enabled": true, "subscriptions": []string{"failed"}, "subject_template": "", "body_template": "",
		"email": object{
			"smtp_host": mail.Host, "smtp_port": mail.Port, "tls_mode": "implicit", "auth_mode": "plain", "username": "bloom", "password": "stand-in",
			"from_address": "bloom@example.test", "from_name": "Bloom", "recipients": []string{"operator@example.test"}, "allow_private": true,
		},
	}, nil)
}

// fillLibrary makes a library with one watch that ended, one that runs, and the
// titles that each person reports. It returns their identifiers by name. From here on,
// Bloom has the fillSettings.
func (s *matrixSite) fillLibrary(ctx context.Context, t *testing.T) map[string]string {
	t.Helper()
	films := s.jellyfin.AddLibrary("Matrix films", "movies")
	viewer, item := s.jellyfin.AddUser("Matrix viewer", false), s.jellyfin.AddItem(films, "Movie", "Matrix film", object{"Genres": []string{"Drama"}})
	show := s.jellyfin.AddItem(films, "Series", "Matrix show")
	names := make([]string, 0, 2+3*(len(matrixPeople)+3))
	names = append(names, "Matrix film", "Matrix show")
	for index := range len(matrixPeople) + 3 {
		for _, first := range []int{openTitle, resolvedTitle, freeTitle} {
			name := fmt.Sprint("Title ", first+index)
			s.jellyfin.AddMovie(films, name, first+index)
			names = append(names, name)
		}
	}
	slices.Sort(names)
	s.syncLibraries(ctx, t, map[string][]string{films: names})
	s.jellyfin.AddHistory(viewer, item, "Matrix film", time.Now().AddDate(0, 0, -7), 3600)
	s.runImport(ctx, t, "matrix-history", importJob{State: "completed", Read: 1, Imported: 1})
	s.jellyfin.ClearHistory()
	s.restart(ctx, t, *binary) // A new start begins to follow the media server at once.
	imported := s.waitWatch(ctx, t, "history", viewer, "import", films)
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	s.jellyfin.Play(viewer, "matrix-tv", item) // Bloom sees it in its first look, and then once a minute.
	if err := s.bloom.Start(ctx, *binary, fillSettings...); err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"library": films, "item": item, "series": show, "viewer": viewer,
		"watch": imported, "open watch": s.waitWatch(ctx, t, "now", viewer, "poll", films),
	}
}

// waitWatch waits for the one watch from a source in a list, and returns its identifier.
// It must have its library, which Bloom adds after a poll.
func (s *matrixSite) waitWatch(ctx context.Context, t *testing.T, list, viewer, source, library string) string {
	t.Helper()
	var found []watch
	s.wait(ctx, t, minutePass, "the watch in "+list, func(ctx context.Context) error {
		all, err := s.watches(ctx, list, "matrix-"+list, viewer)
		found = slices.DeleteFunc(slices.Clone(all), func(w watch) bool { return w.Source != source })
		if err == nil && (len(found) != 1 || found[0].LibraryID != library) {
			err = fmt.Errorf("the watches are %+v, want one from %q in the library %s", all, source, library)
		}
		return err
	})
	return found[0].ID
}

// fillSpares adds what nothing uses, because Bloom deletes only that.
func (s *matrixSite) fillSpares(ctx context.Context, t *testing.T) {
	t.Helper()
	var err error
	if s.spare, err = standin.NewJellyfin(ctx, *address); err != nil {
		t.Fatal(err)
	}
	s.closeLater(t, "spare-jellyfin", s.spare.Server)
	var server struct{ Server struct{ ID string } }
	var manager struct{ Manager struct{ ID string } }
	var profile, account struct{ ID string }
	s.do(ctx, t, http.StatusCreated, "spare-server", http.MethodPost, "/media-servers", object{
		"kind": "jellyfin", "name": "Spare", "base_url": s.spare.URL, "api_key": standin.JellyfinKey, "allow_insecure": true,
	}, &server)
	s.do(ctx, t, http.StatusCreated, "spare-manager", http.MethodPost, "/download-managers", object{
		"kind": "radarr", "name": "spare", "base_url": s.radarr.URL, "api_key": standin.ManagerKey, "allow_insecure": true,
	}, &manager)
	s.do(ctx, t, http.StatusCreated, "spare-profile", http.MethodPost, "/request-profiles", object{
		"name": "Spare", "kinds": []string{"movie"}, "download_manager_kind": "radarr", "download_manager_instance": "radarr",
		"quality_profile": "7", "root_folder": "/media", "tags": []string{},
	}, &profile)
	s.removable = map[string]string{}
	for owner, role := range map[string]string{other: memberRole, higher: ownerRole} {
		s.do(ctx, t, http.StatusCreated, "spare-account-"+owner, http.MethodPost, "/accounts",
			object{"username": "without-records-" + owner, "password": memberPassword, "role_ids": []string{role}}, &account)
		s.removable[owner] = account.ID
	}
	maps.Copy(s.shared, map[string]string{"spare server": server.Server.ID, "spare jellyfin": s.spare.URL, "spare manager": manager.Manager.ID, "spare profile": profile.ID})
}

// fillInviting leaves an open invite, a signup that stopped halfway, and a password reset.
func (s *matrixSite) fillInviting(ctx context.Context, t *testing.T) {
	t.Helper()
	var open, halfway struct {
		Code   string
		Invite struct{ ID string }
	}
	s.do(ctx, t, http.StatusCreated, "matrix-invite", http.MethodPost, "/invites", object{"media_server_id": s.serverID, "label": "Matrix invite"}, &open)
	s.do(ctx, t, http.StatusCreated, "matrix-halfway", http.MethodPost, "/invites", object{"media_server_id": s.serverID, "label": "Matrix halfway"}, &halfway)
	s.jellyfin.RefuseChanges("Matrix halfway", true)
	s.do(ctx, t, http.StatusBadGateway, "matrix-signup", http.MethodPost, "/invite/"+halfway.Code+"/accept", object{"username": "Matrix halfway", "password": memberPassword}, nil)
	var reset struct {
		Path string `json:"reset_path"`
	}
	s.do(ctx, t, http.StatusCreated, "matrix-reset", http.MethodPost, s.people()+"/"+s.shared["viewer"]+"/password-reset", nil, &reset)
	maps.Copy(s.shared, map[string]string{
		"invite": open.Invite.ID, "code": open.Code, "used invite": halfway.Invite.ID, "reset": reset.Path[strings.LastIndex(reset.Path, "/")+1:],
		"failure": s.firstID(ctx, t, "/invites/provisioning-failures"), "halfway person": s.jellyfin.UserID("Matrix halfway"),
	})
}

// Each person has a title of their own in each of these rows of numbers.
const openTitle, resolvedTitle, freeTitle, askedTitle, sentTitle, followedTitle, closedTitle, alsoFollowedTitle = 5100, 5200, 5300, 5400, 5500, 5600, 5700, 5800

// confirmation finds the code in the link of a confirmation message.
var confirmation = regexp.MustCompile(`/confirm-email/([A-Za-z0-9_-]+)`)

// fillPerson makes an account with one record of each kind. It is a member while it
// makes them, also when it keeps no role.
func (s *matrixSite) fillPerson(ctx context.Context, t *testing.T, person string, index int) map[string]string {
	t.Helper()
	name, media := username(person), "Media of "+person
	var account, report, resolved, search struct{ ID string }
	s.do(ctx, t, http.StatusCreated, name, http.MethodPost, "/accounts", object{"username": name, "password": memberPassword, "role_ids": []string{memberRole, s.shared["keys role"]}}, &account)
	mediaID := s.jellyfin.AddUser(media, false)
	s.do(ctx, t, http.StatusOK, name+"-link", http.MethodPut, "/accounts/"+account.ID+"/media-users/"+s.serverID, object{"media_user_id": mediaID}, nil)
	// One of several links must be the one that goes.
	s.do(ctx, t, http.StatusOK, name+"-link-too", http.MethodPut, "/accounts/"+account.ID+"/media-users/"+s.shared["spare server"],
		object{"media_user_id": s.spare.AddUser(media, false)}, nil)
	s.do(ctx, t, http.StatusOK, name+"-quota", http.MethodPut, "/accounts/"+account.ID+"/request-quota",
		object{"movie_limit": 50, "movie_period_days": 7, "season_limit": 50, "season_period_days": 7}, nil)
	s.setExpiry(ctx, t, http.StatusNoContent, mediaID, time.Now().AddDate(0, 6, 0))
	removable := cmp.Or(s.removable[person], account.ID)
	discord := strconv.Itoa(10000000000000001 + index)
	s.do(ctx, t, http.StatusOK, name+"-discord", http.MethodPut, "/accounts/"+account.ID+"/discord", object{"discord_id": discord}, nil)
	client, err := s.bloom.SignIn(ctx, name, memberPassword)
	if err != nil {
		t.Fatal(err)
	}
	s.member = client // The next requests are theirs.
	asked, sent, closed := s.ask(ctx, t, "movie", askedTitle+index), s.ask(ctx, t, "movie", sentTitle+index), s.ask(ctx, t, "movie", closedTitle+index)
	s.do(ctx, t, http.StatusOK, name+"-closed", http.MethodPost, "/requests/"+closed+"/decline", object{"reason": "Not now"}, nil)
	s.approve(ctx, t, sent)
	s.waitStatus(ctx, t, sent, "processing")
	var sessions struct{ Items []struct{ ID string } }
	var key, keyToo struct {
		Key    string
		APIKey struct{ ID string } `json:"api_key"`
	}
	problem := func(title int) object {
		return object{"kind": "movie", "provider_id": strconv.Itoa(title), "problem": "video", "text": "Text of " + person}
	}
	followed, alsoFollowed := strconv.Itoa(followedTitle+index), strconv.Itoa(alsoFollowedTitle+index)
	for _, title := range []int{askedTitle, closedTitle, followedTitle, alsoFollowedTitle} {
		s.tmdb.Release(title+index, map[int]string{digital: inDays(20)})
	}
	err = errors.Join(
		client.Expect(ctx, http.StatusCreated, name+"-report", http.MethodPost, "/problem-reports", problem(openTitle+index), &report),
		client.Expect(ctx, http.StatusCreated, name+"-resolved", http.MethodPost, "/problem-reports", problem(resolvedTitle+index), &resolved),
		s.api.Expect(ctx, http.StatusOK, name+"-resolve", http.MethodPost, "/problem-reports/"+resolved.ID+"/resolve", nil, nil),
		client.Expect(ctx, http.StatusNoContent, name+"-subscribe", http.MethodPost, "/titles/tmdb/"+followed+"/subscription", nil, nil),
		client.Expect(ctx, http.StatusNoContent, name+"-follow", http.MethodPut, "/me/followed-titles/tmdb/"+followed, object{"kinds": []string{"movie"}}, nil),
		client.Expect(ctx, http.StatusNoContent, name+"-subscribe-too", http.MethodPost, "/titles/tmdb/"+alsoFollowed+"/subscription", nil, nil),
		client.Expect(ctx, http.StatusNoContent, name+"-follow-too", http.MethodPut, "/me/followed-titles/tmdb/"+alsoFollowed, object{"kinds": []string{"movie"}}, nil),
		client.Expect(ctx, http.StatusCreated, name+"-key", http.MethodPost, "/me/api-keys", object{"name": "Key of " + person}, &key),
		client.Expect(ctx, http.StatusCreated, name+"-key-too", http.MethodPost, "/me/api-keys", object{"name": "Other key of " + person, "lifetime": "never"}, &keyToo),
		client.Expect(ctx, http.StatusAccepted, name+"-search", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": "Search of " + person}, &search),
		client.Expect(ctx, http.StatusOK, name+"-sessions", http.MethodGet, "/me/sessions", nil, &sessions))
	if err != nil || len(sessions.Items) != 1 {
		t.Fatalf("%s: %d sessions, want one: %v", person, len(sessions.Items), err)
	}
	address := name + "@example.test"
	s.enterAddress(ctx, t, s.mail, client, address, true)
	return map[string]string{
		"account": account.ID, "username": name, "session record": storedToken(strings.TrimPrefix(client.Cookie(), "bloom_session=")), "media user": mediaID, "media name": media, "discord": discord, "email": address,
		"request": asked, "sent request": sent, "closed request": closed, "asked title": strconv.Itoa(askedTitle + index), "removable account": removable,
		"report": report.ID, "resolved report": resolved.ID, "session": sessions.Items[0].ID, "search": search.ID,
		"followed title": followed, "key itself": key.Key, "calling key": key.APIKey.ID, "key": keyToo.APIKey.ID, "also followed title": alsoFollowed, "unreported title": strconv.Itoa(freeTitle + index),
		"email code": s.enterAddress(ctx, t, s.mail, client, "new-"+address, false),
	}
}

// enterAddress returns the code that came by mail, and uses it if it should.
func (s *site) enterAddress(
	ctx context.Context, t *testing.T, mail *standin.Mail, client *harness.Client, email string, confirm bool,
) string {
	t.Helper()
	status, answer, err := client.Send(ctx, http.MethodPut, "/me/contact/email", object{"email": email})
	messages := mail.Messages()
	if err != nil || status >= 300 || len(messages) == 0 {
		t.Fatalf("enter the address %s: %d %s (%v), %d messages", email, status, answer, err, len(messages))
	}
	match := confirmation.FindStringSubmatch(messages[len(messages)-1].Text)
	if match == nil {
		t.Fatalf("no link in the message %q", messages[len(messages)-1])
	}
	if confirm {
		if status, answer, err = client.Send(ctx, http.MethodPost, "/me/contact/email/confirm", object{"code": match[1]}); err != nil || status >= 300 {
			t.Fatalf("confirm the address %s: %d %s (%v)", email, status, answer, err)
		}
	}
	return match[1]
}

// storedToken is how the database has a session: one of several must have its name.
func storedToken(token string) string {
	digest := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

const memberRole, ownerRole = "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000001"

// giveRoles makes each person what their name says. Everybody also gets a role
// without permissions, so that one can be taken away.
func (s *matrixSite) giveRoles(ctx context.Context, t *testing.T) {
	t.Helper()
	var catalog struct{ Permissions []struct{ ID string } }
	s.do(ctx, t, http.StatusOK, "permissions", http.MethodGet, "/auth/permissions", nil, &catalog)
	var almost, deputies []string
	for _, permission := range catalog.Permissions {
		if permission.ID != "stats.read.all" {
			almost = append(almost, permission.ID)
		}
		if permission.ID != "reports.manage" {
			deputies = append(deputies, permission.ID)
		}
	}
	addRole := func(name string, permissions ...string) string {
		var role struct{ ID string }
		s.do(ctx, t, http.StatusCreated, "role-"+name, http.MethodPost, "/roles", object{"name": "matrix " + name, "permissions": append([]string{}, permissions...)}, &role)
		return role.ID
	}
	roles := map[string]string{
		"member role": memberRole, "owner role": ownerRole, "custom role": addRole("free", "stats.read.own"), "held role": addRole("held"),
		"approver role": addRole("approver", "requests.approve"), "almost owner role": addRole("almost owner", almost...),
		"deputy role": addRole("deputy", deputies...), "strong role": addRole("strong", "stats.read.all"),
	}
	s.do(ctx, t, http.StatusOK, "role-quota", http.MethodPut, "/roles/"+roles["custom role"]+"/request-quota",
		object{"movie_limit": 9, "movie_period_days": 7, "season_limit": 9, "season_period_days": 7}, nil)
	for person, records := range s.own {
		held := "/accounts/" + records["account"] + "/roles/"
		s.do(ctx, t, http.StatusNoContent, "hold-"+person, http.MethodPut, held+roles["held role"], nil, nil)
		if person == higher {
			s.do(ctx, t, http.StatusNoContent, "give-"+person, http.MethodPut, held+ownerRole, nil, nil)
		}
		if role := roles[person+" role"]; role != "" && role != memberRole {
			s.do(ctx, t, http.StatusNoContent, "give-"+person, http.MethodPut, held+role, nil, nil)
		}
		s.do(ctx, t, http.StatusNoContent, "take-keys-"+person, http.MethodDelete, held+s.shared["keys role"], nil, nil)
		if person == "nobody" {
			s.do(ctx, t, http.StatusNoContent, "take-"+person, http.MethodDelete, held+memberRole, nil, nil)
		}
	}
	maps.Copy(s.shared, roles)
}

// holdSends makes each download that somebody sends wait for years. Otherwise the worker gets
// its file, and sometimes that is before the matrix reads what the call changed, or during
// the next call.
var holdSends = map[string][]string{
	"sqlite": {`CREATE TRIGGER hold_sends AFTER INSERT ON downloads
		BEGIN UPDATE downloads SET next_try_at = '2100-01-01T00:00:00.000000Z' WHERE id = NEW.id; END`},
	"postgres": {
		`CREATE FUNCTION hold_sends() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.next_try_at := '2100-01-01T00:00:00Z'; RETURN NEW; END $$`,
		`CREATE TRIGGER hold_sends BEFORE INSERT ON downloads FOR EACH ROW EXECUTE FUNCTION hold_sends()`,
	},
}

// addDownloads leaves one that was not sent, one that is uncertain, and one whose job failed. The
// looks change none, because the client knows no job of theirs.
func (s *matrixSite) addDownloads(ctx context.Context, t *testing.T) {
	t.Helper()
	const at = "'2026-03-04T05:06:07.000000Z'"
	insert := func(id, phase, mark string) string {
		return `INSERT INTO downloads (id, client_id, client_kind, client_name, site_id, site_name, protocol, fingerprint, release_name,
			mark, phase, next_try_at, claim_until, intent_at, restores_seen, created_at, updated_at)
			SELECT '` + id + `', '` + s.shared["download client"] + `', 'sabnzbd', 'Matrix client', 'gone', 'Removed site', 'newznab', '` + id + `', 'Old release',
			'bloom-` + strings.Repeat(mark, 26) + `', '` + phase + `', ` + at + `, ` + at + `, ` + at + `, COUNT(*), ` + at + `, ` + at + ` FROM restores`
	}
	s.shared["download"], s.shared["uncertain download"] = "00000000-0000-4000-8000-0000000000d1", "00000000-0000-4000-8000-0000000000d2"
	s.shared["ended download"], s.shared["removable download"] = "00000000-0000-4000-8000-0000000000d3", "00000000-0000-4000-8000-0000000000d4"
	s.shared["blocked release"] = "00000000-0000-4000-8000-0000000000d5"
	// This one is at the client, and stays there after each removal. So Bloom must not look.
	s.downloadClients.Put(standin.ClientJob{Client: "sabnzbd", ID: "904", Name: "Old release [bloom-" + strings.Repeat("d", 26) + "]", Finished: true, Stays: true})
	pool := s.open(t)
	defer func() { closeIt(t, pool.Close) }()
	nextLook := time.Now().UTC().Add(14 * time.Minute).Format("2006-01-02T15:04:05.000000Z") // Not further ahead than a clock can be.
	for _, statement := range []string{
		`UPDATE download_clients SET next_look_at = '` + nextLook + `'`,
		insert(s.shared["download"], "failed", "a"), insert(s.shared["uncertain download"], "uncertain", "b"), insert(s.shared["ended download"], "following", "c"),
		// The client has it no more, so no look changes it.
		`INSERT INTO blocked_releases (id, fingerprint, release_name, site_name, protocol, blocked_at) VALUES ('` + s.shared["blocked release"] + `', 'print', 'Bad release', 'Matrix site', 'newznab', ` + at + `)`,
		`UPDATE downloads SET job_state = 'failed', looked_at = intent_at, ended_at = intent_at, absent_since = intent_at, is_missing = TRUE WHERE phase = 'following'`,
		insert(s.shared["removable download"], "following", "d"),
		`UPDATE downloads SET job_id = '904', job_state = 'failed', looked_at = intent_at, ended_at = intent_at WHERE id = '` + s.shared["removable download"] + `'`,
	} {
		if _, err := pool.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	for _, statement := range holdSends[s.database.Driver] {
		if _, err := pool.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.ExecContext(ctx, "UPDATE downloads SET sealed_ref = $1", bytes.Repeat([]byte{0, 1, 255}, 8)); err != nil {
		t.Fatal(err)
	}
}

// addAskedDownload leaves a failed download for the title that a person asked for. Its client was
// removed, so no other call changes it.
func (s *matrixSite) addAskedDownload(ctx context.Context, t *testing.T, person string, index int) {
	t.Helper()
	const at = "'2026-03-04T05:06:07.000000Z'"
	s.shared["removed client"] = "00000000-0000-4000-8000-0000000000e0"
	id := fmt.Sprintf("00000000-0000-4000-8000-0000000000f%d", index)
	s.own[person]["asked download"] = id
	title := fmt.Sprintf(`{"kind":"movie","tmdb_id":%[1]d,"name":"Title %[1]d","year":2020}`, askedTitle+index)
	changed, err := records.Exec(ctx, s.database.Driver, s.database.DSN, `INSERT INTO downloads (id, client_id, client_kind, client_name, site_id, site_name, protocol,
		fingerprint, release_name, title, mark, phase, job_state, next_try_at, claim_until, intent_at, looked_at, ended_at, restores_seen, created_at, updated_at)
		SELECT '`+id+`', '`+s.shared["removed client"]+`', 'sabnzbd', 'Removed client', 'gone', 'Removed site', 'newznab', '`+id+`', 'Asked release', '`+title+`',
		'bloom-`+strings.Repeat(string(rune('e'+index)), 26)+`', 'following', 'failed', `+at+`, `+at+`, `+at+`, `+at+`, `+at+`, COUNT(*), `+at+`, `+at+` FROM restores`)
	if err != nil || changed != 1 {
		t.Fatalf("stored %d downloads (%v), want 1", changed, err)
	}
}
