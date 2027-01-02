//go:build runtime

package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

const (
	slowSignup = 15 * time.Second
	// writeLimit is how long another write may take while a signup runs.
	writeLimit = 2 * time.Second
	// watchLimit is the way of a watch into the database: the poll before it ends its
	// write, the next one comes after the interval of one second and its variation of
	// a tenth, and then the watch is written.
	watchLimit = 1100*time.Millisecond + 2*writeLimit
	// settleLimit is the two minutes of a stored signup, and time for the worker.
	settleLimit = 2*time.Minute + 20*time.Second
)

type signupCheck struct {
	name string
	run  func(context.Context, *testing.T, *signupSite)
}

// signupChecks has one installation for each list, and its checks run one after
// the other.
var signupChecks = map[string][]signupCheck{
	"signup": {
		{"signup-slow", checkSlowSignup},
		{"signup-last-use", checkLastUse},
		{"signup-refused", checkRefusedSignup},
		{"signup-browser-closed", checkClosedBrowser},
		{"signup-overlap", checkOverlap},
	},
	"signup-stops": {
		{"signup-late", checkLateSignup},
		{"signup-killed", checkKilledSignups},
	},
}

type signupSite struct {
	*site
	late signupInvite
}

type signupInvite struct {
	Code   string
	Invite struct{ ID string }
}

// TestSignup is the proof for signups at a slow media server: Bloom goes on, and
// an invite makes no more people than it allows, also when Bloom ends in between.
func TestSignup(t *testing.T) {
	t.Parallel()
	checks := signupChecks
	if *older != "" {
		checks = map[string][]signupCheck{"signup": {{"signup-back", checkSignupsBack}}}
	}
	count := 0
	for _, list := range checks {
		count += len(list)
	}
	databases := strings.Split(*engines, ",")
	ctx := expect(t, count*len(databases), 6*time.Minute)
	for _, engine := range databases {
		for site, list := range checks {
			t.Run(engine+"-"+site, func(t *testing.T) {
				t.Parallel()
				s := &signupSite{site: newSite(ctx, t, engine, engine+"-"+site, *binary)}
				s.runChecks(ctx, t, list)
			})
		}
	}
}

func (s *signupSite) runChecks(ctx context.Context, t *testing.T, checks []signupCheck) {
	t.Helper()
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			t.Cleanup(func() { record(t, s.evidence) })
			check.run(ctx, t, s)
		})
	}
}

func (s *signupSite) invite(ctx context.Context, t *testing.T, label string) signupInvite {
	t.Helper()
	var invite signupInvite
	s.do(ctx, t, http.StatusCreated, "signup-"+label, http.MethodPost, "/invites",
		object{"media_server_id": s.serverID, "label": label, "max_uses": 1}, &invite)
	return invite
}

// signUp accepts an invite as a visitor and returns the status, or 0 without an answer.
func (s *signupSite) signUp(ctx context.Context, invite signupInvite, username string) int {
	status, _, err := s.bloom.Visitor().Send(ctx, http.MethodPost, "/invite/"+invite.Code+"/accept",
		object{"username": username, "password": memberPassword})
	if err != nil {
		return 0
	}
	return status
}

func (s *signupSite) start(ctx context.Context, invite signupInvite, username string) <-chan int {
	answer := make(chan int, 1)
	go func() { answer <- s.signUp(ctx, invite, username) }()
	return answer
}

func (s *signupSite) uses(ctx context.Context, t *testing.T, invite signupInvite, want int) {
	t.Helper()
	var stored struct {
		UseCount int `json:"use_count"`
	}
	s.do(ctx, t, http.StatusOK, "signup-uses", http.MethodGet, "/invites/"+invite.Invite.ID, nil, &stored)
	if stored.UseCount != want {
		t.Errorf("the invite has %d uses, want %d", stored.UseCount, want)
	}
}

// waitFor ends when the media server got the signup, or the change, of a person.
func (s *signupSite) waitFor(ctx context.Context, t *testing.T, path, username string) {
	t.Helper()
	s.wait(ctx, t, shortPass, "the media server is asked for "+username, func(context.Context) error {
		for _, call := range s.jellyfin.Calls(http.MethodPost, path) {
			if strings.Contains(call.Body, `"`+username+`"`) || path != "/Users/New" {
				return nil
			}
		}
		return errors.New("not yet")
	})
}

// checkSlowSignup: while the media server works on a signup, everybody else can
// sign in, a watch starts, and a library sync stores its items.
func checkSlowSignup(ctx context.Context, t *testing.T, s *signupSite) {
	t.Helper()
	library := s.jellyfin.AddLibrary("Slow films", "movies")
	film := s.jellyfin.AddItem(library, "Movie", "Slow Film")
	viewer, warm := s.jellyfin.AddUser("Slow viewer", false), s.jellyfin.AddUser("Warm viewer", false)
	watching := func(userID string) func(context.Context) error {
		return func(ctx context.Context) error {
			found, err := s.watches(ctx, "now", "signup-watch", userID)
			if err == nil && len(found) != 1 {
				err = fmt.Errorf("found %d watches", len(found))
			}
			return err
		}
	}
	// Bloom looks for new media servers once a minute. Then it polls each second
	// while somebody watches.
	s.jellyfin.Play(warm, "warm-tv", film)
	s.wait(ctx, t, minutePass, "Bloom follows the media server", watching(warm))
	s.jellyfin.TreatSignup("Slowpoke", standin.Signup{Before: slowSignup})
	s.jellyfin.SlowUserList(slowSignup)
	defer s.jellyfin.SlowUserList(0)
	answer := s.start(ctx, s.invite(ctx, t, "slow"), "Slowpoke")
	s.waitFor(ctx, t, "/Users/New", "Slowpoke")
	var group sync.WaitGroup
	group.Go(func() {
		began := time.Now()
		s.jellyfin.Play(viewer, "slow-tv", film)
		if !s.timed(ctx, t, "a watch and its poll", watchLimit, watching(viewer)) {
			for _, poll := range s.jellyfin.Calls(http.MethodGet, "/Sessions") {
				if poll.At.After(began) {
					t.Logf("poll after %s: %d", poll.At.Sub(began).Round(time.Millisecond), poll.Status)
				}
			}
		}
	})
	group.Go(func() {
		s.timed(ctx, t, "asking for a library sync", writeLimit, func(ctx context.Context) error {
			return s.api.Expect(ctx, http.StatusAccepted, "signup-sync", http.MethodPost, "/media-servers/"+s.serverID+"/catalog/sync", nil, nil)
		})
		s.timed(ctx, t, "a library sync page", writeLimit, func(ctx context.Context) error {
			return s.libraryHas(ctx, "signup-library", library, "Slow Film")
		})
	})
	signIns := s.signInUntil(ctx, t, answer)
	group.Wait()
	s.jellyfin.Stop("slow-tv")
	s.jellyfin.Stop("warm-tv")
	// The create and the lookup after it both got no answer. Nobody can judge that yet.
	if entries := s.entriesFor(ctx, t, "Slowpoke"); entries != 0 {
		t.Errorf("the operator can already dismiss the slow signup: %d entries", entries)
	}
	if signIns < 5 {
		t.Errorf("only %d sign-ins while the signup ran", signIns)
	}
}

// signInUntil signs in again and again until the signup answers, and returns how often.
func (s *signupSite) signInUntil(ctx context.Context, t *testing.T, answer <-chan int) int {
	t.Helper()
	for count := 1; ; count++ {
		began := time.Now()
		_, err := s.bloom.SignIn(ctx, "admin", harness.OwnerPassword)
		if took := time.Since(began); err != nil || took > writeLimit {
			t.Errorf("sign-in %d took %s: %v", count, took, err)
		}
		select {
		case status := <-answer:
			fmt.Printf("NOTE\t%s\t%d sign-ins while the signup ran; it answered %d\n", t.Name(), count, status)
			return count
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// entriesFor counts every entry of a person that the operator sees.
func (s *signupSite) entriesFor(ctx context.Context, t *testing.T, username string) int {
	t.Helper()
	var failures struct {
		Items []struct{ Username string }
	}
	s.do(ctx, t, http.StatusOK, "signup-entries", http.MethodGet, "/invites/provisioning-failures", nil, &failures)
	count := 0
	for _, failure := range failures.Items {
		if failure.Username == username {
			count++
		}
	}
	return count
}

func (s *signupSite) timed(ctx context.Context, t *testing.T, what string, limit time.Duration, check func(context.Context) error) bool {
	t.Helper()
	began := time.Now()
	err := harness.Eventually(ctx, limit, check)
	fmt.Printf("NOTE\t%s\t%s took %s\n", t.Name(), what, time.Since(began).Round(time.Millisecond))
	if err != nil {
		t.Errorf("%s: %v", what, err)
	}
	return err == nil
}

// checkLastUse: ten people take the last use at the same moment.
func checkLastUse(ctx context.Context, t *testing.T, s *signupSite) {
	t.Helper()
	invite := s.invite(ctx, t, "last use")
	answers := make([]<-chan int, 0, 10)
	for person := range cap(answers) {
		name := fmt.Sprint("Racer ", person)
		s.jellyfin.TreatSignup(name, standin.Signup{After: time.Second})
		answers = append(answers, s.start(ctx, invite, name))
	}
	count := map[int]int{}
	for _, answer := range answers {
		count[<-answer]++
	}
	// A few get "busy", because Bloom takes a limited number of signups at a time.
	if count[http.StatusCreated] != 1 || count[http.StatusCreated]+count[http.StatusNotFound]+count[http.StatusServiceUnavailable] != 10 {
		t.Errorf("the answers are %v, want one 201 and else 404 or 503", count)
	}
	people := 0
	for person := range 10 {
		if s.jellyfin.HasUser(fmt.Sprint("Racer ", person)) {
			people++
		}
	}
	if people != 1 {
		t.Errorf("the media server has %d of the ten people, want one", people)
	}
	s.uses(ctx, t, invite, 1)
}

// checkRefusedSignup: a refused name gives the use back at once.
func checkRefusedSignup(ctx context.Context, t *testing.T, s *signupSite) {
	t.Helper()
	invite := s.invite(ctx, t, "refused")
	s.jellyfin.TreatSignup("Taken", standin.Signup{Refuse: true})
	if status := s.signUp(ctx, invite, "Taken"); status != http.StatusConflict {
		t.Errorf("the refused name got %d, want 409", status)
	}
	s.uses(ctx, t, invite, 0)
	if status := s.signUp(ctx, invite, "Second try"); status != http.StatusCreated {
		t.Errorf("the second try got %d, want 201", status)
	}
	s.uses(ctx, t, invite, 1)
}

// checkClosedBrowser: the signup of a closed browser still ends, and it is counted.
func checkClosedBrowser(ctx context.Context, t *testing.T, s *signupSite) {
	t.Helper()
	invite := s.invite(ctx, t, "closed browser")
	s.jellyfin.TreatSignup("Impatient", standin.Signup{After: 2 * time.Second})
	browser, closeBrowser := context.WithCancel(ctx)
	defer closeBrowser()
	answer := s.start(browser, invite, "Impatient")
	s.waitFor(ctx, t, "/Users/New", "Impatient")
	closeBrowser()
	<-answer
	time.Sleep(4 * time.Second)
	if !s.jellyfin.HasUser("Impatient") {
		t.Error("the person is gone")
	}
	s.uses(ctx, t, invite, 1)
	if left, err := s.unfinished(ctx, "Impatient"); err != nil || left {
		t.Errorf("the signup is listed as unfinished: %t, %v", left, err)
	}
}

// checkOverlap: an administrator changes the new person before the signup can. The
// signup waits for that change, and both of them work.
func checkOverlap(ctx context.Context, t *testing.T, s *signupSite) {
	t.Helper()
	invite := s.invite(ctx, t, "overlap")
	s.jellyfin.TreatSignup("Overlap", standin.Signup{After: time.Second, Policy: 1500 * time.Millisecond})
	answer := s.start(ctx, invite, "Overlap")
	var id string
	s.wait(ctx, t, shortPass, "the person exists", func(context.Context) error {
		if id = s.jellyfin.UserID("Overlap"); id == "" {
			return errors.New("not yet")
		}
		return nil
	})
	kept := make(chan struct{})
	stuck := time.AfterFunc(stuckChange, func() {
		defer close(kept)
		s.keepStuckChange(ctx, t)
	})
	changed, body, err := s.api.Send(ctx, http.MethodPatch, s.people()+"/"+id, object{"disabled": true})
	if !stuck.Stop() {
		<-kept
	}
	if err != nil || changed >= http.StatusBadRequest {
		t.Errorf("the administrator got %d (%v): %s", changed, err, body)
	}
	if status := <-answer; status != http.StatusCreated {
		t.Errorf("the signup got %d, want 201", status)
	}
	if deletes := len(s.jellyfin.Calls(http.MethodDelete, "/Users/"+id)); deletes != 0 || !s.jellyfin.Disabled(id) {
		t.Errorf("%d deletes, disabled: %t; want no delete and the change of the administrator", deletes, s.jellyfin.Disabled(id))
	}
	s.uses(ctx, t, invite, 1)
}

// stuckChange is when the signup of checkOverlap has lost: it has 5 s, and its own change of
// the person needs 1.5 s of them. The change of the administrator needs 1.5 s too.
const stuckChange = 3500 * time.Millisecond

// keepStuckChange writes down who waits for what: the locks and the signups in the
// database, the connections of the media server with their unsent bytes and repeats, and
// each goroutine of Bloom, which ends with that. The signup has already failed.
func (s *signupSite) keepStuckChange(ctx context.Context, t *testing.T) {
	t.Helper()
	t.Errorf("the change of the administrator still runs after %s; see overlap-*.txt, server.log and the end of each call in jellyfin-calls.json", stuckChange)
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	began := time.Now().UTC().Format(time.RFC3339Nano)
	stored, err := records.Read(readCtx, s.database.Driver, s.database.DSN)
	if err != nil {
		t.Errorf("read the locks: %v", err)
	}
	connections, err := connectionsOf(s.jellyfin.URL)
	if err != nil {
		t.Logf("no list of connections: %v", err)
	}
	if err := s.bloom.Dump(); err != nil {
		t.Error(err)
	}
	locks := fmt.Sprintf("read at %s\nmedia_user_locks: %v\ninvite_provisioning_failures: %v\n", began,
		stored["media_user_locks"].Rows, stored["invite_provisioning_failures"].Rows)
	for name, content := range map[string][]byte{"overlap-locks.txt": []byte(locks), "overlap-connections.txt": []byte(connections)} {
		if err := os.WriteFile(filepath.Join(s.evidence, name), content, 0o600); err != nil {
			t.Error(err)
		}
	}
}

// connectionsOf returns what Linux knows about each TCP connection of a server, and the
// head of the table.
func connectionsOf(address string) (string, error) {
	_, port, _ := strings.Cut(strings.TrimPrefix(address, "http://"), ":")
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return "", fmt.Errorf("read the port of %s: %w", address, err)
	}
	table, err := os.ReadFile("/proc/net/tcp")
	if err != nil {
		return "", err
	}
	head, rest, _ := strings.Cut(string(table), "\n")
	kept := []string{head}
	for line := range strings.Lines(rest) {
		if strings.Contains(line, fmt.Sprintf(":%04X ", number)) {
			kept = append(kept, strings.TrimRight(line, " \n"))
		}
	}
	return strings.Join(kept, "\n") + "\n", nil
}

// checkLateSignup: Bloom gives up, and the media server creates the person later.
// The invite must not take a second person in between.
func checkLateSignup(ctx context.Context, t *testing.T, s *signupSite) {
	t.Helper()
	s.late = s.invite(ctx, t, "late")
	s.jellyfin.TreatSignup("Latecomer", standin.Signup{Before: slowSignup})
	began := time.Now()
	if status := s.signUp(ctx, s.late, "Latecomer"); status < http.StatusInternalServerError {
		t.Errorf("the slow signup got %d, want an error of the media server", status)
	}
	if status := s.signUp(ctx, s.late, "Queue jumper"); status == http.StatusCreated {
		t.Error("the invite took a second person while the first signup was not settled")
	}
	time.Sleep(time.Until(began.Add(slowSignup + time.Second)))
	if !s.jellyfin.HasUser("Latecomer") || s.jellyfin.HasUser("Queue jumper") {
		t.Errorf("first person: %t, second person: %t, want only the first", s.jellyfin.HasUser("Latecomer"), s.jellyfin.HasUser("Queue jumper"))
	}
}

// killSignups kills Bloom during three signups: before the person exists, after
// it, and after Bloom knows the person.
func (s *signupSite) killSignups(ctx context.Context, t *testing.T) (never, unknown, known signupInvite) {
	t.Helper()
	never, unknown, known = s.invite(ctx, t, "never"), s.invite(ctx, t, "unknown"), s.invite(ctx, t, "known")
	s.jellyfin.TreatSignup("Never", standin.Signup{Before: time.Minute, Abandon: true})
	s.jellyfin.TreatSignup("Unknown", standin.Signup{After: time.Minute})
	s.jellyfin.TreatSignup("Known", standin.Signup{Policy: time.Minute})
	s.start(ctx, known, "Known")
	s.wait(ctx, t, shortPass, "Known exists", func(context.Context) error {
		if id := s.jellyfin.UserID("Known"); id == "" || len(s.jellyfin.Calls(http.MethodPost, "/Users/"+id)) == 0 {
			return errors.New("not yet")
		}
		return nil
	})
	s.start(ctx, never, "Never")
	s.start(ctx, unknown, "Unknown")
	s.waitFor(ctx, t, "/Users/New", "Never")
	s.wait(ctx, t, shortPass, "Unknown exists", func(context.Context) error {
		if !s.jellyfin.HasUser("Unknown") {
			return errors.New("not yet")
		}
		return nil
	})
	if err := s.bloom.Kill(); err != nil {
		t.Fatal(err)
	}
	s.jellyfin.TreatSignup("Known", standin.Signup{})
	return never, unknown, known
}

// checkKilledSignups: after the next start, each signup is settled by itself or
// waits for the operator, and no invite takes a second person before that.
func checkKilledSignups(ctx context.Context, t *testing.T, s *signupSite) {
	t.Helper()
	never, unknown, known := s.killSignups(ctx, t)
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	for name, invite := range map[string]signupInvite{"never": never, "unknown": unknown, "known": known} {
		if status := s.signUp(ctx, invite, "Early "+name); status == http.StatusCreated {
			t.Errorf("the invite %q took a second person before its first signup was settled", name)
		}
	}
	s.checkSettled(ctx, t, never, unknown, known)
}

func (s *signupSite) checkSettled(ctx context.Context, t *testing.T, never, unknown, known signupInvite) {
	t.Helper()
	s.wait(ctx, t, settleLimit, "the signups are settled", func(ctx context.Context) error {
		err := s.operatorSees(ctx, map[string]bool{"Never": false, "Known": false, "Unknown": true, "Latecomer": true})
		if err != nil {
			return err
		}
		if s.jellyfin.HasUser("Known") {
			return errors.New("the person of the interrupted signup is still there")
		}
		for name, invite := range map[string]signupInvite{"Again never": never, "Again known": known} {
			if status := s.signUp(ctx, invite, name); status != http.StatusCreated && !s.jellyfin.HasUser(name) {
				return fmt.Errorf("the signup of %s answers %d", name, status)
			}
		}
		return nil
	})
	s.uses(ctx, t, never, 1)
	s.uses(ctx, t, known, 1)
	for name, invite := range map[string]signupInvite{"unknown": unknown, "late": s.late} {
		s.uses(ctx, t, invite, 0)
		if status := s.signUp(ctx, invite, "Over "+name); status != http.StatusNotFound {
			t.Errorf("the unsettled invite %q answers %d, want 404", name, status)
		}
	}
}

// unfinished tells whether an operator sees the signup of this person. Each
// entry must need the operator.
func (s *signupSite) unfinished(ctx context.Context, username string) (bool, error) {
	var failures struct {
		Items []struct {
			Username  string
			LastError string `json:"last_error"`
		}
	}
	err := s.api.Expect(ctx, http.StatusOK, "signup-unfinished", http.MethodGet, "/invites/provisioning-failures", nil, &failures)
	for _, failure := range failures.Items {
		if failure.Username == username && strings.Contains(failure.LastError, "manual resolution required") {
			return true, err
		}
	}
	return false, err
}

// operatorSees compares who is listed for the operator with who should be.
func (s *signupSite) operatorSees(ctx context.Context, people map[string]bool) error {
	for name, want := range people {
		listed, err := s.unfinished(ctx, name)
		if err != nil {
			return err
		}
		if listed != want {
			return fmt.Errorf("%s is listed for the operator: %t, want %t", name, listed, want)
		}
	}
	return nil
}

// checkSignupsBack: the older version starts on the same database. It takes none
// of the three invites, and then settles each signup as its own unfinished ones:
// it removes the person that Bloom knew, and asks the operator about the others. A
// version since #251 says that the invite is busy, and only asks about a person that
// exists.
func checkSignupsBack(ctx context.Context, t *testing.T, s *signupSite) {
	t.Helper()
	never, unknown, known := s.killSignups(ctx, t)
	if err := s.bloom.Start(ctx, *older); err != nil {
		t.Fatal(err)
	}
	early := http.StatusNotFound
	if *olderSettles {
		early = http.StatusServiceUnavailable
	}
	for name, invite := range map[string]signupInvite{"never": never, "unknown": unknown, "known": known} {
		if status := s.signUp(ctx, invite, "Early "+name); status != early {
			t.Errorf("the invite %q answers %d before its first signup is settled, want %d", name, status, early)
		}
	}
	s.endSignupLeases(ctx, t)
	s.wait(ctx, t, shortPass, "the older version settles the signups", func(ctx context.Context) error {
		if err := s.operatorSees(ctx, map[string]bool{"Never": !*olderSettles, "Known": false, "Unknown": true}); err != nil {
			return err
		}
		if s.jellyfin.HasUser("Known") {
			return errors.New("the person of the interrupted signup is still there")
		}
		return s.storedSignups(ctx, map[string]bool{"Never": !*olderSettles, "Known": false, "Unknown": true})
	})
	if !*olderSettles {
		s.dismiss(ctx, t, "Never")
	}
	for name, invite := range map[string]signupInvite{"Again never": never, "Again known": known} {
		if status := s.signUp(ctx, invite, name); status != http.StatusCreated {
			t.Errorf("the signup of %s answers %d, want 201", name, status)
		}
		s.uses(ctx, t, invite, 1)
	}
	s.uses(ctx, t, unknown, 0)
}

// storedSignups compares whose signup is stored as unfinished with whose should be. The
// list for the operator leaves out a signup that no worker has taken up yet, so a person
// who is not on it can still be waiting.
func (s *signupSite) storedSignups(ctx context.Context, people map[string]bool) error {
	stored, err := records.Read(ctx, s.database.Driver, s.database.DSN)
	if err != nil {
		return err
	}
	found := make(map[string]bool)
	for _, row := range stored["invite_provisioning_failures"].Rows {
		found[strings.Trim(row["username"], "'")] = true
	}
	for name, want := range people {
		if found[name] != want {
			return fmt.Errorf("the signup of %s is stored: %t, want %t", name, found[name], want)
		}
	}
	return nil
}

// endSignupLeases moves the stored end of the signups and of the lock of the one
// known person, so that nobody waits two minutes. Signups begin at different times, so
// that of Never ends last, a few seconds after the others.
func (s *signupSite) endSignupLeases(ctx context.Context, t *testing.T) {
	t.Helper()
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	const ended = "2020-01-01T00:00:00.000000Z"
	last := time.Now().UTC().Add(5 * time.Second).Format("2006-01-02T15:04:05.000000Z")
	const signups = "UPDATE invite_provisioning_failures SET lease_expires_at = '%s' WHERE attempts = 0 AND lease_token <> '' AND username %s 'Never'"
	for name, move := range map[string]struct {
		statement string
		rows      int64
	}{
		"signups":     {fmt.Sprintf(signups, ended, "<>"), 2},
		"last signup": {fmt.Sprintf(signups, last, "="), 1},
		"locks":       {"UPDATE media_user_locks SET expires_at = '" + ended + "'", 1},
	} {
		moved, err := records.Exec(ctx, s.database.Driver, s.database.DSN, move.statement)
		if err != nil || moved != move.rows {
			t.Fatalf("moved %d %s (%v), want %d", moved, name, err, move.rows)
		}
	}
	if err := s.bloom.Start(ctx, *older); err != nil {
		t.Fatal(err)
	}
}

func (s *signupSite) dismiss(ctx context.Context, t *testing.T, username string) {
	t.Helper()
	var failures struct {
		Items []struct{ ID, Username string }
	}
	s.do(ctx, t, http.StatusOK, "signup-dismiss", http.MethodGet, "/invites/provisioning-failures", nil, &failures)
	for _, failure := range failures.Items {
		if failure.Username == username {
			s.do(ctx, t, http.StatusNoContent, "signup-dismissed", http.MethodDelete, "/invites/provisioning-failures/"+failure.ID, nil, nil)
			return
		}
	}
	t.Fatalf("no unfinished signup of %s", username)
}
