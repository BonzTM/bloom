package access

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/records"
)

// The run reads its routes from the running version. This finds a new route sooner.
func TestEachRouteHasACallAndAResult(t *testing.T) {
	t.Parallel()
	table, err := os.ReadFile("../../../internal/runtime/testdata/routes.golden")
	if err != nil {
		t.Fatal(err)
	}
	var routes []string
	for line := range strings.Lines(string(table)) {
		fields := strings.Fields(line)
		routes = append(routes, fields[0]+" "+strings.TrimPrefix(fields[1], "/api/v1"))
	}
	matrix, err := Expected()
	if err != nil {
		t.Fatal(err)
	}
	if err := Check(routes, matrix); err != nil {
		t.Fatal(err)
	}
	for _, wrong := range [][]string{
		nil, routes[1:], append(slices.Clone(routes), "GET /new"), append(slices.Clone(routes), "POST /new"), append(slices.Clone(routes), "GET /new/{thing}"),
	} {
		if Check(wrong, matrix) == nil {
			t.Errorf("no error for %d routes that do not fit", len(wrong))
		}
	}
}

func TestDifferencesFindsEachKind(t *testing.T) {
	t.Parallel()
	expected, err := parse("# a comment\nGET /a\n\tvisitor | 401\n\towner | 200\n")
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]struct {
		observed Matrix
		want     int
	}{
		"equal":       {Matrix{"GET /a": {"visitor | 401", "owner | 200"}}, 0},
		"let in":      {Matrix{"GET /a": {"visitor, owner | 200"}}, 3},
		"a new route": {Matrix{"GET /a": {"visitor | 401", "owner | 200"}, "GET /b": {"owner | 200"}}, 2},
		"nothing ran": {Matrix{}, 3},
	}
	for name, test := range tests {
		if found := expected.Differences(test.observed); len(found) != test.want {
			t.Errorf("%s: %q, want %d", name, found, test.want)
		}
	}
	for _, wrong := range []string{"\tvisitor | 401\n", "GET /a\n\tx\nGET /a\n\ty\n"} {
		if _, err := parse(wrong); err == nil {
			t.Errorf("no error for %q", wrong)
		}
	}
}

// The results come from a run, and the rules from a person.
func TestTheResultsFollowTheRules(t *testing.T) {
	t.Parallel()
	matrix, err := Expected()
	if err != nil {
		t.Fatal(err)
	}
	for _, wrong := range matrix.CheckRules() {
		t.Error(wrong)
	}
}

func TestCheckRulesFindsAWrongResult(t *testing.T) {
	t.Parallel()
	const rest = "visitor | 401 unauthorized\n\tnobody | 403 forbidden\n\t"
	tests := map[string]struct {
		rules, results string
		wrong          int
	}{
		"right":              {"needs: users.manage", rest + "member, approver | 403 forbidden\n\talmost owner, owner | 200", 0},
		"let in":             {"needs: users.manage", rest + "member | 403 forbidden\n\tapprover, almost owner, owner | 200", 1},
		"kept out":           {"needs: requests.create or users.manage", rest + "member | 403 forbidden\n\tapprover, almost owner, owner | 200", 1},
		"one of two":         {"needs: users.manage and stats.read.all", rest + "member, approver | 403 forbidden\n\talmost owner, owner | 200", 1},
		"another refusal":    {"needs: users.manage", rest + "member, approver | 404 not_found\n\talmost owner, owner | 200", 2},
		"no rule":            {"", rest + "member, approver, almost owner, owner | 200", 6},
		"unknown permission": {"needs: users.mange", rest + "member, approver, almost owner, owner | 403 forbidden", 6},
		"somebody missing":   {"needs: users.manage", "visitor | 401 unauthorized\n\towner | 200", 1},
		"a foreign record": {
			"needs: requests.create\n\tother needs: requests.approve, else 404 not_found",
			"other: visitor | 401 unauthorized\n\tother: nobody | 403 forbidden\n\tother: member, approver, almost owner, owner | 200", 1,
		},
		"a foreign record in a list": {
			"needs: requests.create\n\tthe records of others need: requests.approve",
			rest + "member, approver, almost owner, owner | 200 | sees «own request», «third request» x3", 1,
		},
		"a list without the others": {
			"needs: requests.create\n\tthe records of others need: requests.approve",
			rest + "member, approver, almost owner, owner | 200 | sees «own request»", 3,
		},
	}
	for name, test := range tests {
		matrix, err := parse("GET /a\n\t" + test.rules + "\n\t" + test.results + "\n")
		if err != nil {
			t.Fatal(err)
		}
		if wrong := matrix.CheckRules(); len(wrong) != test.wrong {
			t.Errorf("%s: %q, want %d", name, wrong, test.wrong)
		}
	}
}

const (
	knownID = "11111111-1111-4111-8111-111111111111"
	alsoID  = "22222222-2222-4222-8222-222222222222"
	newID   = "33333333-3333-4333-8333-333333333333"
	laterID = "44444444-4444-4444-8444-444444444444"
	before  = "2026-12-01T10:00:00.5Z"
)

var (
	began = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	names = Names{knownID: "third request/a", alsoID: "third request/b", "5101": "own title"}
	known = Known{canonical(before): true}
	start = records.Snapshot{"sessions": {Rows: map[string]records.Row{
		"token='a'": {"token": "'a'", "account": "'" + knownID + "'"}, "token='b'": {"token": "'b'", "account": "'" + knownID + "'"},
	}}}
)

func observe(t *testing.T, result Result) Outcome {
	t.Helper()
	if result.Status == 0 {
		result.Status = 200
	}
	if result.Began.IsZero() {
		result.Began = began
	}
	outcome, err := Observe(names, known, start, result)
	if err != nil {
		t.Fatal(err)
	}
	return outcome
}

func answer(body string) Result { return Result{Body: []byte(body)} }

func stored(column, value string) Result {
	return Result{Found: []records.Difference{{Table: "quotas", Key: "id='1'", Column: column, What: records.Changed, After: records.Row{column: value}}}}
}

func added(row records.Row) Result {
	return Result{Found: []records.Difference{{Table: "events", What: records.NewRow, After: row}}}
}

func export(t *testing.T, line string) Result {
	t.Helper()
	var body bytes.Buffer
	archive := zip.NewWriter(&body)
	file, err := archive.Create("watches.jsonl")
	if err == nil {
		_, err = file.Write([]byte(line))
	}
	if err = errors.Join(err, archive.Close()); err != nil {
		t.Fatal(err)
	}
	return Result{Body: body.Bytes()}
}

// Each pair is one that an earlier form of this comparison took for equal. inMatrix
// tells that the checked-in matrix must show it too, and not only the comparison of
// two ways of signing in.
func TestObserveFindsEachDifference(t *testing.T) {
	t.Parallel()
	item := func(id string) string { return `{"id":"` + id + `"}` }
	tests := map[string]struct {
		first, second Result
		inMatrix      bool
	}{
		"a missing record":              {answer("[" + item(knownID) + "," + item(alsoID) + "]"), answer("[" + item(knownID) + "]"), true},
		"another record":                {answer(item(knownID)), answer(item(alsoID)), false},
		"a record twice":                {answer("[" + item(knownID) + "]"), answer("[" + item(knownID) + "," + item(knownID) + "]"), true},
		"an empty CSV":                  {answer("id,name\n" + knownID + ",Film\n"), answer("id,name\n"), true},
		"another CSV row":               {answer("id,name\n1,Film\n"), answer("id,name\n1,Show\n"), false},
		"an empty ZIP":                  {export(t, item(knownID)+"\n"), export(t, ""), true},
		"another image":                 {answer("\x89PNG1"), answer("\x89PNG2"), false},
		"a field that everybody gets":   {answer(`{"a":1}`), answer(`{"a":1,"b":2}`), true},
		"a long field name":             {answer(`{"a_long_field_name_of_one_kind":1}`), answer(`{"a_long_field_name_of_two_kind":1}`), true},
		"a stored number":               {stored("movie_limit", "3"), stored("movie_limit", "9"), true},
		"a stored end":                  {stored("expires_at", "'2027-01-08T10:00:01Z'"), stored("expires_at", "'2028-01-08T10:00:01Z'"), true},
		"a value of a new record":       {added(records.Row{"id": "'" + newID + "'", "uses": "1"}), added(records.Row{"id": "'" + newID + "'", "uses": "5"}), true},
		"the owner of a new record":     {added(records.Row{"id": "'" + newID + "'", "by": "'" + knownID + "'"}), added(records.Row{"id": "'" + newID + "'", "by": "'" + newID + "'"}), true},
		"an end a year later":           {answer(`{"expires_at":"2027-02-01T10:00:01Z"}`), answer(`{"expires_at":"2028-02-01T10:00:01Z"}`), false},
		"an old time as a new one":      {answer(`{"at":"` + before + `"}`), answer(`{"at":"2027-01-01T10:00:00.7Z"}`), false},
		"one new record and two":        {answer("[" + item(newID) + "," + item(newID) + "]"), answer("[" + item(newID) + "," + item(laterID) + "]"), false},
		"a mail that does not go":       {Result{Calls: []string{"mail to a@example.test\nText"}}, Result{}, true},
		"a mail to somebody else":       {Result{Calls: []string{"mail to a@example.test\nText"}}, Result{Calls: []string{"mail to b@example.test\nText"}}, true},
		"several changed of one name":   {stored("a", "1"), Result{Found: append(stored("a", "1").Found, records.Difference{Table: "quotas", Key: "id='2'", Column: "a", What: records.Changed, After: records.Row{"a": "1"}})}, true},
		"what stands behind a password": {added(records.Row{"hash": "'$argon2id$v=19$m=1$AAAA$BBBB'", "user": "'a'"}), added(records.Row{"hash": "'$argon2id$v=19$m=1$AAAA$BBBB'", "user": "'b'"}), true},
	}
	lines := func(o Outcome) string {
		return fmt.Sprint(FieldLine([]Outcome{o}), Answers{People: []string{"owner"}, Outcomes: []Outcome{o}}.Lines())
	}
	for name, test := range tests {
		first, second := observe(t, test.first), observe(t, test.second)
		if (Matrix{}).SameWay("owner", "GET /a", first, second) == nil {
			t.Errorf("%s: two ways of signing in look equal", name)
		}
		if (lines(first) != lines(second)) != test.inMatrix {
			t.Errorf("%s: shows in the matrix: %t, want %t\n%s\n%s", name, !test.inMatrix, test.inMatrix, lines(first), lines(second))
		}
	}
}

// The matrix cannot show which of two records with the same names is gone, so it says so.
func TestObserveReportsAnUnclearRecord(t *testing.T) {
	t.Parallel()
	lost := func(tokens ...string) Result {
		var result Result
		for _, token := range tokens {
			key := "token='" + token + "'"
			result.Found = append(result.Found, records.Difference{Table: "sessions", Key: key, What: records.LostRow, Before: start["sessions"].Rows[key]})
		}
		return result
	}
	if one := observe(t, lost("a")); len(one.Unclear) != 1 {
		t.Errorf("one of two equal records: %q", one.Unclear)
	}
	if both := observe(t, lost("a", "b")); len(both.Unclear) != 0 {
		t.Errorf("both of them: %q", both.Unclear)
	}
}

// A year has 366 days now and then, and a slow run asks later than it prepared.
func TestObserveKnowsATimeThatWasSent(t *testing.T) {
	t.Parallel()
	for _, began := range []time.Time{began, time.Date(2027, 3, 1, 10, 0, 0, 0, time.UTC), began.Add(7 * time.Minute)} {
		sent := began.Add(-6*time.Minute).AddDate(1, 0, 0)
		result := stored("expires_at", "'"+sent.Format("2006-01-02 15:04:05")+"+00'")
		result.Began = began
		outcome, err := Observe(Names{sent.Format(time.RFC3339): "next year"}, known, start, result)
		if err != nil || !slices.Equal(outcome.Changes, []string{"~quotas(id=1) expires_at=«next year»"}) {
			t.Errorf("from %s: %q (%v)", began, outcome.Changes, err)
		}
	}
}

// One call at two moments has other identifiers, times and codes, and means the same.
func TestObserveComparesNewValuesByTheirMeaning(t *testing.T) {
	t.Parallel()
	call := func(id, code string, began time.Time) Result {
		at := began.Add(time.Second).Format(time.RFC3339Nano)
		end := began.Add(7*24*time.Hour + time.Second)
		return Result{
			Began: began, Body: []byte(`{"id":"` + id + `","at":"` + at + `","code":"` + code + `","ends":"` + end.Format(time.RFC3339Nano) + `","number":5101,"active_seconds":` + strconv.Itoa(began.Minute()) + `}`),
			Found: []records.Difference{
				// Two equal rows but for new identifiers, which come in any order.
				{Table: "links", What: records.NewRow, After: records.Row{"event": "'" + id + "'"}},
				{Table: "links", What: records.NewRow, After: records.Row{"event": "'" + id[:24] + "000000000000'"}},
				{Table: "events", What: records.NewRow, After: records.Row{"id": "'" + id[:24] + "000000000000'", "kind": "'a'"}},
				{Table: "events", What: records.NewRow, After: records.Row{"id": "'" + id + "'", "at": "'" + at + "'", "ends": strconv.FormatInt(end.UnixMicro(), 10), "on": "true"}},
				{Table: "requests", Key: "id='" + knownID + "'", Column: "status", What: records.Changed, After: records.Row{"status": "'approved'"}},
			},
			Calls: []string{"radarr POST /movie\n" + id}, Logs: []string{"request.approve success"},
		}
	}
	first := observe(t, call(newID, "AAAA5101-aaaaaaaaaaaaaaaaaaaaaaaa", began))
	later := call(laterID, "ZU6YVJHZUJ4QPFXSQBBNUVXVJQ", began.Add(1234567*time.Millisecond))
	later.Found[0], later.Found[1] = later.Found[1], later.Found[0]
	same := observe(t, later)
	if err := (Matrix{}).SameWay("owner", "GET /a", first, same); err != nil {
		t.Error(err)
	}
	want := []string{
		"+events(at=<now> ends=<now+7d> id=<new events 1> on=1)", "+events(id=<new events 2> kind=a)",
		"+links(event=<new events 1>)", "+links(event=<new events 2>)", "~requests(«third request») status=approved", "radarr POST /movie",
	}
	if !slices.Equal(first.Changes, want) || !slices.Equal(first.Sees, []string{"«own title»"}) {
		t.Errorf("changes %q and sees %q", first.Changes, first.Sees)
	}
}

// A fingerprint of a release is another one in each installation, and there from before the
// call. So it must not decide which new link is the first.
func TestTheOrderDoesNotDependOnAFingerprint(t *testing.T) {
	t.Parallel()
	bytes := func(digit string) string { return "X'" + strings.Repeat(digit, 32) + "'" }
	outcome := func(alpha, beta string) []string {
		found := []records.Difference{
			{Table: "results", What: records.NewRow, After: records.Row{"fingerprint": alpha, "link": bytes("c"), "site": "'Alpha'"}},
			{Table: "results", What: records.NewRow, After: records.Row{"fingerprint": beta, "link": bytes("d"), "site": "'Beta'"}},
		}
		before := records.Snapshot{"results": {Rows: map[string]records.Row{"1": {"fingerprint": alpha}, "2": {"fingerprint": beta}}}}
		result, err := Observe(Names{}, NewKnown(before), before, Result{Status: 200, Began: began, Found: found})
		if err != nil {
			t.Fatal(err)
		}
		return result.Changes
	}
	if one, other := outcome(bytes("a"), bytes("b")), outcome(bytes("b"), bytes("a")); !slices.Equal(one, other) {
		t.Errorf("the same changes are %q and %q", one, other)
	}
}

func TestSameWayKnowsWhereAKeyIsRefused(t *testing.T) {
	t.Parallel()
	matrix := Matrix{"PUT /a": {"needs: users.manage", withAKey}, "GET /a": {"needs: users.manage"}}
	refusedWith := func(body, log string, found ...records.Difference) Outcome {
		return observe(t, Result{Status: 403, Body: []byte(body), Found: found, Logs: []string{log}})
	}
	const log, message = "auth.api_key denied session_required", `"message":"an API key cannot change how people sign in; sign in to Bloom for this"`
	refusal := func(code string, found ...records.Difference) Outcome {
		return refusedWith(`{"code":"`+code+`",`+message+`,"request_id":"5f"}`, log, found...)
	}
	done, other := observe(t, answer(`{"a":1}`)), observe(t, answer(`{"a":2}`))
	needsSession, forbidden := refusal("session_required"), refusal("forbidden")
	current := func(text string, found ...records.Difference) Outcome {
		result := answer(text)
		result.Found = found
		return observe(t, result)
	}
	browser := current(`{"items":[{"current":true,"name":"a"},{"current":false}]}`)
	for name, test := range map[string]struct {
		route        string
		session, key Outcome
		different    bool
	}{
		"both may":                            {"GET /a", done, done, false},
		"another answer":                      {"GET /a", done, other, true},
		"a key is refused without a rule":     {"GET /a", done, needsSession, true},
		"a key is refused by the rule":        {"PUT /a", done, needsSession, false},
		"a key may what the rule forbids":     {"PUT /a", done, done, true},
		"both lack the permission":            {"PUT /a", forbidden, forbidden, false},
		"a key lacks the permission alone":    {"PUT /a", done, forbidden, true},
		"a refused key changes something":     {"PUT /a", done, refusal("session_required", stored("a", "1").Found...), true},
		"a refusal with another person":       {"PUT /a", done, refusedWith(`{"code":"session_required",`+message+`,"request_id":"5f","items":[{"username":"other-person"}]}`, log), true},
		"a refusal with another message":      {"PUT /a", done, refusedWith(`{"code":"session_required","message":"other-person","request_id":"5f"}`, log), true},
		"a refusal without a request":         {"PUT /a", done, refusedWith(`{"code":"session_required",`+message+`}`, log), true},
		"a refusal with data as the request":  {"PUT /a", done, refusedWith(`{"code":"session_required",`+message+`,"request_id":{"username":"other-person"}}`, log), true},
		"a refusal with another log":          {"PUT /a", done, refusedWith(`{"code":"session_required",`+message+`,"request_id":"5f"}`, "auth.login success"), true},
		"no current session":                  {"GET /me/sessions", browser, current(`{"items":[{"current":false,"name":"a"},{"current":false}]}`), false},
		"a current session with a key":        {"GET /me/sessions", browser, browser, true},
		"no current session and another name": {"GET /me/sessions", browser, current(`{"items":[{"current":false,"name":"b"},{"current":false}]}`), true},
		"no current session and a change":     {"GET /me/sessions", browser, current(`{"items":[{"current":false,"name":"a"},{"current":false}]}`, stored("a", "1").Found...), true},
		"no current session and a refusal":    {"GET /me/sessions", browser, forbidden, true},
		"that difference on another route":    {"GET /a", browser, current(`{"items":[{"current":false,"name":"a"},{"current":false}]}`), true},
	} {
		if err := matrix.SameWay("owner", test.route, test.session, test.key); (err != nil) != test.different {
			t.Errorf("%s: %v, want a difference: %t", name, err, test.different)
		}
	}
}

func TestLinesShowWhoGotLess(t *testing.T) {
	t.Parallel()
	refused := answer(`{"code":"forbidden","message":"no"}`)
	refused.Status = 403
	full := observe(t, answer(`{"id":1,"profile":{"name":"x"}}`))
	lines := Answers{Record: "own", People: []string{"visitor", "member", "approver", "owner", "nobody"}, Outcomes: []Outcome{
		observe(t, refused), observe(t, answer(`{"id":1}`)), full, full, observe(t, answer(`{}`)),
	}}.Lines()
	want := []string{"own: visitor | 403 forbidden", "own: member | 200 | without .profile", "own: approver, owner | 200", "own: nobody | 200 | without .id, .profile"}
	if !slices.Equal(lines, want) {
		t.Errorf("lines %q, want %q", lines, want)
	}
}
