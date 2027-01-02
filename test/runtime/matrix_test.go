//go:build runtime

package runtime_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/access"
	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// TestAccess is the matrix of OP-7 in spec 0006: every person calls every route that
// the running version mounts, for own and foreign records, with a valid body and
// from the same records. Each answer and change must be in access/matrix.txt.
func TestAccess(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	ctx := expect(t, len(strings.Split(*engines, ",")), 10*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := &matrixSite{
				site:    newSite(ctx, t, engine, engine+"-access", *binary),
				own:     map[string]map[string]string{},
				clients: map[string][]*harness.Client{}, matrix: access.Matrix{}, heard: map[string]int{},
			}
			t.Cleanup(func() { record(t, s.evidence) })
			s.fillMatrix(ctx, t)
			s.checkMatrix(ctx, t)
		})
	}
}

func (s *matrixSite) checkMatrix(ctx context.Context, t *testing.T) {
	t.Helper()
	expected, err := access.Expected()
	if err != nil {
		t.Fatal(err)
	}
	s.expected = expected
	routes := s.mountedRoutes(t)
	if err := access.Check(routes, expected); err != nil {
		t.Error(err)
	}
	began, calls := time.Now(), 0
	for _, route := range routes {
		calls += s.askEverybody(ctx, t, route)
	}
	t.Logf("%d calls of %d routes in %s", calls, len(routes), time.Since(began).Round(time.Second))
	if err := os.WriteFile(filepath.Join(s.evidence, "matrix.txt"), []byte(s.matrix.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, difference := range expected.Differences(s.matrix) {
		t.Error(difference)
	}
}

// mountedRoutes reads what the running version serves from its log.
func (s *matrixSite) mountedRoutes(t *testing.T) []string {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(s.evidence, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	var routes []string
	for line := range strings.Lines(string(log)) {
		var entry struct {
			Msg    string
			Routes []string
		}
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Msg == "routes mounted" {
			routes = entry.Routes // The last start counts.
		}
	}
	for index, route := range routes {
		routes[index] = strings.Replace(route, " /api/v1", " ", 1)
	}
	if len(routes) == 0 {
		t.Fatal("this version does not log which routes it mounts")
	}
	return routes
}

// asked is one question about a route, for the records of one kind of owner.
type asked struct {
	target string
	people []string
	call   access.Call
}

// questions returns what the check asks about a route. A route for the records of a
// person is called for the own and for a foreign one. Control over an account is also
// tried on somebody who holds every permission.
func (s *matrixSite) questions(route string, call access.Call) []asked {
	signedIn := matrixPeople[1:] // A visitor has no records.
	if call.Elsewhere {
		return []asked{{"no sign-in", matrixPeople, call}, {"valid sign-in", matrixPeople, call}}
	}
	questions := []asked{{"", matrixPeople, call}}
	text := call.Path + call.Body
	if s.personal(text) {
		questions = []asked{{"own", signedIn, call}, {other, matrixPeople, call}}
	}
	if overAccount(route, text) {
		questions = append(questions, asked{higher, append(slices.Clone(matrixPeople), deputy), call})
	}
	if call.Stronger != nil {
		questions = append(questions, asked{"stronger", matrixPeople, call.WithStronger()})
	}
	return questions
}

// overAccount tells whether a route acts on the account or the media user that
// somebody else signs in with.
func overAccount(route, text string) bool {
	if strings.Contains(route, " /auth/") {
		return false
	}
	return strings.Contains(text, "account}") || strings.Contains(text, "{media user}")
}

// askEverybody calls one route as each person, and returns the number of calls.
func (s *matrixSite) askEverybody(ctx context.Context, t *testing.T, route string) int {
	t.Helper()
	path, err := access.Path(route)
	if err != nil {
		return 0 // access.Check has reported it.
	}
	call := access.Calls[route]
	call.Path = cmp.Or(call.Path, path)
	calls := 0
	var all []access.Outcome
	for _, question := range s.questions(route, call) {
		answers := access.Answers{Record: question.target, People: question.people}
		for _, person := range question.people {
			outcome := s.askEachWay(ctx, t, person, question.target, route, question.call)
			answers.Outcomes = append(answers.Outcomes, outcome)
			calls += len(ways)
			if len(outcome.Unclear) > 0 {
				t.Errorf("%s as %s: the matrix cannot tell which record changed: %q; give them different names", route, person, outcome.Unclear)
			}
		}
		s.matrix[route], all = append(s.matrix[route], answers.Lines()...), append(all, answers.Outcomes...)
	}
	s.matrix[route] = slices.Concat(s.expected.Rules(route), access.FieldLine(all), s.matrix[route])
	return calls
}

func (s *matrixSite) personal(text string) bool {
	for name := range s.own[other] {
		if strings.Contains(text, "{"+name+"}") {
			return true
		}
	}
	return false
}

// askEachWay returns the outcome of the first way of signing in. The others must not differ.
func (s *matrixSite) askEachWay(ctx context.Context, t *testing.T, person, target, route string, call access.Call) access.Outcome {
	t.Helper()
	owner := person
	switch target {
	case "own":
	case higher:
		owner = higher
	default:
		owner = other
	}
	path := call.Path
	if call.Query != "" {
		path += "?" + call.Query
	}
	var fill []string
	for _, known := range []map[string]string{s.shared, s.own[owner]} {
		for name, value := range known {
			fill = append(fill, "{"+name+"}", value)
		}
	}
	filler := strings.NewReplacer(fill...)
	method, _, _ := strings.Cut(route, " ")
	contentType := "application/json"
	if call.Form {
		contentType = "application/x-www-form-urlencoded"
	}
	if call.Archive {
		contentType = "application/zip"
	}
	var first access.Outcome
	// One begin for all ways. Otherwise a record that turns two minutes old in between differs.
	began := time.Now()
	for index, client := range s.clients[person] {
		outcome := s.askOnce(ctx, t, s.namesFor(person), began, func() (int, []byte, error) {
			if target == "valid sign-in" {
				return client.FinishElsewhere(ctx)
			}
			return client.SendText(ctx, method, filler.Replace(path), contentType, filler.Replace(call.Body))
		}, method == http.MethodGet, target == "valid sign-in")
		if index == 0 {
			first = outcome
		} else if err := s.expected.SameWay(person, route, first, outcome); err != nil {
			t.Errorf("%s and %s: %v", ways[0].name, ways[index].name, err)
		}
		if ways[index].name == "key" && person != visitor {
			if err := access.KeyLeavesSignInAlone(person, route, outcome); err != nil {
				t.Error(err)
			}
		}
	}
	return first
}

// namesFor names every record as one person sees it. The foreign records that they ask
// for are of "other", and those of everybody else are of a "third" person. The part
// after the slash tells those apart when two ways of signing in are compared.
func (s *matrixSite) namesFor(person string) access.Names {
	names := access.Names{}
	for name, id := range s.shared {
		names[id] = name
	}
	for owner, known := range s.own {
		whose, who := "third ", "/"+owner
		switch owner {
		case person:
			whose, who = "own ", ""
		case other:
			whose, who = "other ", ""
		case higher:
			whose, who = "higher ", ""
		}
		// One record can have two names here. The first one counts.
		for _, name := range slices.Backward(slices.Sorted(maps.Keys(known))) {
			names[known[name]] = whose + name + who
		}
	}
	return names
}

// askOnce sends one call, reads what it changed from the database and from the
// stand-ins, and brings everything back.
func (s *matrixSite) askOnce(ctx context.Context, t *testing.T, names access.Names, began time.Time, send func() (int, []byte, error), reads, twoSteps bool) access.Outcome {
	t.Helper()
	s.outsideCalls(s.heard)
	result := access.Result{Began: began}
	var err error
	if result.Status, result.Body, err = send(); err != nil {
		t.Fatal(err)
	}
	result.Logs = s.securityLog(t)
	if twoSteps && result.Status < 400 { // A key is refused in the first step.
		result.Logs = append(result.Logs, s.securityLog(t)...)
	}
	var after records.Snapshot
	if reads && !twoSteps || result.Status >= 400 {
		after = s.read(ctx, t)
	} else {
		after = s.settled(ctx, t)
	}
	changes := records.Compare(s.start, after)
	if err = s.records.Undo(ctx, s.start, slices.DeleteFunc(slices.Clone(changes), newCheck)); err != nil {
		t.Fatal(err)
	}
	result.People = s.peopleChanges()
	result.Found, result.Calls = slices.DeleteFunc(withoutPassing(changes), unrelated), s.outsideCalls(s.heard)
	outcome, err := access.Observe(names, s.known, s.start, result)
	if err != nil {
		t.Fatal(err)
	}
	s.restore()
	return outcome
}

// newCheck is a new result for a connection, or a look at the alerts. It stays: Bloom forgets one after two
// minutes, so the ones from the start would be gone when the calls take longer.
func newCheck(d records.Difference) bool {
	return (d.Table == "connection_health" || d.Table == "alert_watch") && d.What == records.Changed
}

// peopleChanges compares who can sign in at the media servers with the start.
func (s *matrixSite) peopleChanges() []string {
	var changes []string
	for name, now := range s.canSignIn() {
		before := s.enabled[name]
		for id, enabled := range now {
			if was, known := before[id]; !known || was != enabled {
				changes = append(changes, fmt.Sprintf("%s: a person exists: true, can sign in: %t", name, enabled))
			}
		}
		for id := range before {
			if _, still := now[id]; !still {
				changes = append(changes, name+": a person is gone")
			}
		}
	}
	return changes
}

func (s *matrixSite) canSignIn() map[string]map[string]bool {
	return map[string]map[string]bool{"jellyfin": s.jellyfin.Enabled(), "spare jellyfin": s.spare.Enabled()}
}

// loaderColumns are what the loader of the definitions writes, soon after a new source.
var loaderColumns = []string{"failures", "failure", "retry_at", "lease_token", "lease_expires_at"}

// passingColumns differ in each run: they come from random values, and holdSends writes the
// last one.
var passingColumns = map[string][]string{"downloads": {"fingerprint", "next_try_at"}, "blocked_releases": {"fingerprint"}}

// withoutPassing leaves these columns out of each new record.
func withoutPassing(changes []records.Difference) []records.Difference {
	for index, change := range changes {
		if passing := passingColumns[change.Table]; change.What == records.NewRow && passing != nil {
			changes[index].After = maps.Clone(change.After)
			for _, column := range passing {
				delete(changes[index].After, column)
			}
		}
	}
	return changes
}

// unrelated changes say nothing about the call: each request of a signed-in person
// moves the end of the session, and workers note how each connection and channel answers.
// Only the worker of the calendar writes its tables, once a minute.
func unrelated(d records.Difference) bool {
	return stuckSend(d) || d.Table == "connection_health" || d.Table == "download_clients" && (d.Column == "next_look_at" || d.Column == "look_number") || d.Table == "alert_watch" || d.Table == "definition_source" && slices.Contains(loaderColumns, d.Column) || d.Table == "indexer_sites" && (d.Column == "called_at" || d.Column == "free_at") || strings.HasPrefix(d.Table, "calendar_") || d.Table == "notification_channels" && d.Column == "updated_at" ||
		d.Table == "sessions" && d.What == records.Changed && (d.Column == "data" || d.Column == "expiry")
}

// stuckSend is the alert about the uncertain download of addDownloads. Bloom looks every 15
// seconds, counts its time, and drops it while a call has the module off. Every other alert
// counts: none of them has a cause here that begins or ends by itself.
func stuckSend(d records.Difference) bool {
	row := d.After
	if row == nil {
		row = d.Before
	}
	return d.Table == "alerts" && text(row["kind"]) == "sends_stuck"
}

// outsideCalls returns each call that changes something at an outside service, and
// its body in the next line. after has the number of known calls of each service.
func (s *matrixSite) outsideCalls(after map[string]int) []string {
	var calls []string
	for name, server := range map[string]*standin.Server{
		"jellyfin": s.jellyfin.Server, "spare jellyfin": s.spare.Server, "radarr": s.radarr.Server, "sonarr": s.sonarr.Server, "webhook": s.webhook,
	} {
		all := server.Calls("", "")
		for _, call := range all[after[name]:] {
			if call.Method != http.MethodGet {
				target := call.Path
				if call.Query != "" {
					target += "?" + call.Query // It can name the person that the call is about.
				}
				calls = append(calls, name+" "+call.Method+" "+target+"\n"+call.Body)
			}
		}
		after[name] = len(all)
	}
	messages := s.mail.Messages()
	for _, message := range messages[after["mail"]:] {
		calls = append(calls, "mail to "+strings.Join(message.To, " ")+"\n"+message.Text)
	}
	after["mail"] = len(messages)
	return calls
}

// securityLog returns the new entries of the security log that came from a request. It
// waits for the line that Bloom writes when a request has ended.
func (s *matrixSite) securityLog(t *testing.T) []string {
	t.Helper()
	var entries []string
	var text string
	for deadline := time.Now().Add(shortPass); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		for {
			part, err := s.log.ReadString('\n')
			text += part
			if errors.Is(err, io.EOF) {
				break // Bloom writes the rest later.
			}
			var line struct{ Msg, Action, Result, Reason, Permission, Source string }
			if err = errors.Join(err, json.Unmarshal([]byte(text), &line)); err != nil {
				t.Fatal(err)
			}
			text = ""
			if line.Msg == "request" {
				return entries
			}
			if line.Msg == "audit" && line.Source == "127.0.0.1" { // A worker has another source.
				words := []string{line.Action, line.Result, line.Reason, line.Permission}
				entries = append(entries, strings.Join(slices.DeleteFunc(words, func(word string) bool { return word == "" }), " "))
			}
		}
	}
	t.Fatal("Bloom did not log the end of the request")
	return nil
}

func (s *matrixSite) read(ctx context.Context, t *testing.T) records.Snapshot {
	t.Helper()
	snapshot, err := s.records.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

// settled waits until no worker has anything left to do from the last call. After a
// worker had something to do, two snapshots must agree, because it can write once more.
func (s *matrixSite) settled(ctx context.Context, t *testing.T) records.Snapshot {
	t.Helper()
	deadline := time.Now().Add(shortPass)
	for previous := records.Snapshot(nil); ; time.Sleep(20 * time.Millisecond) {
		snapshot := s.read(ctx, t)
		waits := unfinished(snapshot)
		if waits == nil && (previous == nil || len(records.Compare(previous, snapshot)) == 0) {
			return snapshot
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			t.Fatalf("the workers do not come to rest: %v", waits)
		}
		previous = snapshot
	}
}

func noSearchRuns(snapshot records.Snapshot) error {
	for _, row := range snapshot["release_search_sites"].Rows {
		if text(row["state"]) == "searching" {
			return errors.New("a search has not ended")
		}
	}
	return nil
}

func unfinished(snapshot records.Snapshot) error {
	if underWay(snapshot) || unsentMessages(snapshot) > 0 {
		return errors.New("a message waits for its channel")
	}
	if err := noSearchRuns(snapshot); err != nil {
		return err
	}
	waiting := map[string][]string{"requests": {"approved"}, "library_syncs": {"pending", "running"}}
	for table, states := range waiting {
		for _, row := range snapshot[table].Rows {
			if state := text(cmp.Or(row["status"], row["state"])); slices.Contains(states, state) {
				return fmt.Errorf("a record of %s is still %s", table, state)
			}
		}
	}
	for _, event := range snapshot["notification_events"].Rows {
		// A message about a problem report has no such event. It waits for the next
		// hour, because only the event of a request wakes the worker.
		message := find(snapshot["notification_messages"], "event_id", event["id"], "status", "pending")
		if event["fanned_at"] == "NULL" || message != nil {
			return errors.New("an event has unsent messages")
		}
	}
	return nil
}
