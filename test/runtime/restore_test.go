//go:build runtime

package runtime_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/records"
)

// restoreRun is one installation, its backup, and what the backup must bring back.
type restoreRun struct {
	source *site
	// server has the PostgreSQL databases of the restores.
	server *harness.Database
	file   []byte
	backup *records.Backup
	want   map[string]records.Digest
	parts  []restoredPart
	old    oldInstallation
}

var restoreChecks = []struct {
	name string
	run  func(context.Context, *testing.T, *restoreRun)
}{
	{"restore-into-sqlite", func(ctx context.Context, t *testing.T, r *restoreRun) {
		t.Helper()
		r.checkExact(ctx, t, "sqlite", *binary)
	}},
	{"restore-into-postgres", func(ctx context.Context, t *testing.T, r *restoreRun) {
		t.Helper()
		r.checkExact(ctx, t, "postgres", *binary)
	}},
	{"restore-into-later-sqlite", func(ctx context.Context, t *testing.T, r *restoreRun) {
		t.Helper()
		r.checkExact(ctx, t, "sqlite", *later)
	}},
	{"restore-into-later-postgres", func(ctx context.Context, t *testing.T, r *restoreRun) {
		t.Helper()
		r.checkExact(ctx, t, "postgres", *later)
	}},
	{"restore-finds-a-change", checkRestoreControl},
	{"restore-refusals", checkRestoreRefusals},
	{"restore-killed-while-it-loads", checkKilled("it loads")},
	{"restore-killed-while-it-upgrades", checkKilled("it upgrades")},
	{"restore-killed-while-it-finishes", checkKilledFinish},
	{"restore-interrupted", checkInterrupted},
	{"restore-beside-another", checkRestorePair},
	{"restore-beside-a-start", checkStartMeanwhile},
}

// TestRestore proves OP-14 to OP-16 of spec 0006.
func TestRestore(t *testing.T) {
	if *later == "" {
		return // Another suite is the one that runs.
	}
	t.Parallel()
	checks := (len(restoreChecks) + 1) * len(strings.Split(*engines, ","))
	if strings.Contains(*engines, "sqlite") {
		checks++ // restore-and-text
	}
	ctx := expect(t, checks, 15*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			run := newRestoreRun(ctx, t, engine)
			t.Run("each", func(t *testing.T) {
				for _, check := range restoreChecks {
					t.Run(check.name, func(t *testing.T) {
						t.Parallel()
						t.Cleanup(func() { record(t, run.source.evidence) })
						check.run(ctx, t, run)
					})
				}
			})
			t.Run("restore-works-again", func(t *testing.T) {
				t.Cleanup(func() { record(t, run.source.evidence) })
				checkWorksAgain(ctx, t, run)
			})
			if engine != "sqlite" {
				return // PostgreSQL never has a text that it cannot hold.
			}
			t.Run("restore-and-text", func(t *testing.T) {
				t.Cleanup(func() { record(t, run.source.evidence) })
				checkRestoredText(ctx, t, run)
			})
		})
	}
}

// newRestoreRun fills an installation, stops it with work that waits, and backs it up.
func newRestoreRun(ctx context.Context, t *testing.T, engine string) *restoreRun {
	t.Helper()
	s := newSite(ctx, t, engine, engine+"-restore", *binary)
	run := &restoreRun{source: s}
	for _, prepare := range restoredParts {
		run.parts = append(run.parts, prepare(ctx, t, s))
	}
	filled := &upgrade{}
	// The end dates pass while Bloom is stopped.
	s.fill(ctx, t, filled, 2*time.Second)
	run.old = filled.old
	s.addLaterRecords(ctx, t)
	// The lease of the title that Radarr already has lasts ten minutes.
	_, err := records.Exec(ctx, engine, s.database.DSN, `UPDATE requests SET dispatch_lease_expires_at = '2020-01-01T00:00:00.000000Z'
		WHERE status = 'approved' AND dispatch_lease_token <> ''`)
	if err != nil {
		t.Fatal(err)
	}
	run.file = s.backupFile(ctx, t, *binary)
	if run.backup, err = records.ReadBackup(bytes.NewReader(run.file), func(string, records.Row) {}); err != nil {
		t.Fatal(err)
	}
	if run.want, err = records.Digests(ctx, engine, s.database.DSN, nil); err != nil {
		t.Fatal(err)
	}
	checkNoneEmpty(t, withoutEmptyTables(run.want))
	compareDigests(t, run.backup.Digests, run.want)
	run.server, err = harness.NewDatabase(ctx, "postgres", t.TempDir(), false)
	t.Cleanup(func() { closeIt(t, run.server.Close) })
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func withoutEmptyTables(digests map[string]records.Digest) map[string]records.Digest {
	left := maps.Clone(digests)
	for name := range emptyTables {
		delete(left, name)
	}
	return left
}

func (s *site) backupFile(ctx context.Context, t *testing.T, version string) []byte {
	t.Helper()
	name := filepath.Join(t.TempDir(), "backup.zip")
	if _, err := s.bloom.Backup(ctx, version, name, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// target is a new database with a Bloom that has the settings of the source.
type target struct {
	database *harness.Database
	bloom    *harness.Bloom
}

func (r *restoreRun) newTarget(ctx context.Context, t *testing.T, engine string) target {
	t.Helper()
	var database *harness.Database
	var err error
	if engine == "postgres" {
		name := strings.ToLower(strings.NewReplacer("/", "_", "-", "_").Replace(t.Name()))
		database, err = r.server.Another(ctx, fmt.Sprintf("%.40s_%d", name[max(0, len(name)-40):], time.Now().UnixNano()%1e6))
	} else {
		database, err = harness.NewDatabase(ctx, engine, t.TempDir(), false)
	}
	if err != nil {
		t.Fatal(err)
	}
	bloom, err := r.source.bloom.Beside(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	return target{database: database, bloom: bloom}
}

// run ends a command of Bloom and returns its exit code and everything that it said.
func (g target) run(ctx context.Context, t *testing.T, version string, settings []string, file []byte, arguments ...string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	command := g.bloom.Command(ctx, version, settings, arguments...)
	command.Stdin = onlyReader{bytes.NewReader(file)} // A pipe, as from docker.
	output, err := command.CombinedOutput()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode(), string(output)
	}
	if err != nil {
		t.Fatal(err)
	}
	return 0, string(output)
}

type onlyReader struct{ *bytes.Reader }

// WriteTo is hidden, so that the command gets a pipe and no shortcut.
func (o onlyReader) Read(data []byte) (int, error) { return o.Reader.Read(data) }

func (g target) restore(ctx context.Context, t *testing.T, version string, file []byte) {
	t.Helper()
	if code, output := g.run(ctx, t, version, nil, file, "restore", "--yes"); code != 0 {
		t.Fatalf("the restore ended with %d: %s", code, output)
	}
}

// checkExact: every record is the same, and there is one more about the restore.
func (r *restoreRun) checkExact(ctx context.Context, t *testing.T, engine, version string) {
	t.Helper()
	g := r.newTarget(ctx, t, engine)
	g.restore(ctx, t, version, r.file)
	r.compareExact(ctx, t, g)
}

func (r *restoreRun) compareExact(ctx context.Context, t *testing.T, g target) {
	t.Helper()
	if different := r.differences(ctx, t, g); len(different) > 0 {
		t.Errorf("these tables are not as in the original: %q", different)
	}
}

// differences removes the record of this restore first, and it must be there.
func (r *restoreRun) differences(ctx context.Context, t *testing.T, g target) []string {
	t.Helper()
	removed, err := records.Exec(ctx, g.database.Driver, g.database.DSN,
		`DELETE FROM restores WHERE id <> '00000000-0000-4000-8000-0000000000dd'`)
	if err != nil || removed != 1 {
		t.Errorf("there are %d records of this restore (%v), want 1", removed, err)
	}
	found, err := records.Digests(ctx, g.database.Driver, g.database.DSN, r.backup.Columns())
	if err != nil {
		t.Fatal(err)
	}
	var different []string
	restored := (&site{database: g.database}).open(t)
	defer func() { closeIt(t, restored.Close) }()
	sessions := -1
	if err := restored.QueryRowContext(ctx, "SELECT count(*) FROM "+unsavedTable).Scan(&sessions); err != nil || sessions != 0 {
		t.Errorf("%d sessions after the restore, %v", sessions, err)
	}
	for name, digest := range r.want {
		if name != unsavedTable && name != unsavedPasses && found[name] != digest {
			different = append(different, fmt.Sprintf("%s (%d records, want %d)", name, found[name].Records, digest.Records))
		}
	}
	return different
}

// checkRestoreControl: the comparison finds one changed record.
func checkRestoreControl(ctx context.Context, t *testing.T, r *restoreRun) {
	t.Helper()
	g := r.newTarget(ctx, t, "sqlite")
	g.restore(ctx, t, *binary, r.file)
	changed, err := records.Exec(ctx, "sqlite", g.database.DSN,
		`UPDATE sessions SET expiry = expiry + 1 WHERE token = (SELECT min(token) FROM sessions)`)
	if err != nil || changed != 1 {
		t.Fatalf("changed %d sessions, %v", changed, err)
	}
	if different := r.differences(ctx, t, g); len(different) != 1 || !strings.HasPrefix(different[0], "sessions ") {
		t.Errorf("one microsecond in one session was changed, and the comparison found %q", different)
	}
}

// checkRestoreRefusals: each has its own exit code, and everything stays as it was.
func checkRestoreRefusals(ctx context.Context, t *testing.T, r *restoreRun) {
	t.Helper()
	engine := r.source.database.Driver
	changed := bytes.Clone(r.file)
	changed[len(changed)/2] ^= 1
	full, laterFull, empty := r.newTarget(ctx, t, engine), r.newTarget(ctx, t, engine), r.newTarget(ctx, t, engine)
	full.restore(ctx, t, *binary, r.file)
	laterFull.restore(ctx, t, *later, r.file)
	wrongKey := []string{"BLOOM_SECRET_KEY=another-key-0123456789abcdef-0123456789"}
	if code, output := empty.run(ctx, t, *binary, nil, nil, "-migrate"); code != 0 {
		t.Fatalf("migrate: %s", output)
	}
	type refusal struct {
		file      []byte
		into      *target
		settings  []string
		arguments []string
		code      int
		says      string
	}
	refusals := map[string]refusal{
		"nobody confirms":                 {r.file, nil, nil, nil, 3, "--yes"},
		"a database with an installation": {r.file, &full, nil, []string{"--yes"}, 4, "a database already"},
		"a database with only the tables": {r.file, &empty, nil, []string{"--yes"}, 4, "a database already"},
		"a wrong key":                     {r.file, nil, wrongKey, []string{"--yes"}, 5, "BLOOM_SECRET_KEY"},
		"a wrong key without credentials": {empty.backup(ctx, t, *binary), nil, wrongKey, []string{"--yes"}, 5, "BLOOM_SECRET_KEY"},
		"a cut file":                      {r.file[:len(r.file)-1], nil, nil, []string{"--yes"}, 6, "not a complete backup"},
		"half a file":                     {r.file[:len(r.file)/2], nil, nil, []string{"--yes"}, 6, "not a complete backup"},
		"a changed file":                  {changed, nil, nil, []string{"--yes"}, 6, "not a complete backup"},
		"a later version":                 {laterFull.backup(ctx, t, *later), nil, nil, []string{"--yes"}, 7, "later version"},
	}
	for place, file := range damagedFiles(t, r.file) {
		refusals["damage: "+place] = refusal{file, nil, nil, []string{"--yes"}, 6, "not a complete backup"}
	}
	for name, test := range refusals {
		into := test.into
		if into == nil {
			fresh := r.newTarget(ctx, t, engine)
			into = &fresh
		}
		before := into.state(ctx, t)
		code, output := into.run(ctx, t, *binary, test.settings, test.file, append([]string{"restore"}, test.arguments...)...)
		if code != test.code || !strings.Contains(output, test.says) {
			t.Errorf("%s: exit code %d, want %d and %q: %s", name, code, test.code, test.says, output)
		}
		if after := into.state(ctx, t); !maps.Equal(before, after) {
			t.Errorf("%s: the refused restore changed %v to %v", name, before, after)
		}
	}
}

// state is everything at the destination: the files of SQLite with their bytes, or the
// tables of PostgreSQL with their records, and each private place of a restore.
func (g target) state(ctx context.Context, t *testing.T) map[string]string {
	t.Helper()
	state := map[string]string{}
	if g.database.Driver == "sqlite" {
		files, err := filepath.Glob(filepath.Join(filepath.Dir(g.file()), "*"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			content, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			state[filepath.Base(file)] = fmt.Sprintf("%x", sha256.Sum256(content))
		}
		return state
	}
	tables, err := records.Digests(ctx, g.database.Driver, g.database.DSN, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, digest := range tables {
		state[name] = fmt.Sprintf("%d %x", digest.Records, digest.Sum)
	}
	pool := (&site{database: g.database}).open(t)
	defer func() { closeIt(t, pool.Close) }()
	rows, err := pool.QueryContext(ctx, "SELECT nspname FROM pg_namespace WHERE nspname LIKE 'bloom_restore_%'")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		state[name] = "private place"
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return state
}

func (g target) file() string {
	name, _, _ := strings.Cut(strings.TrimPrefix(g.database.DSN, "file:"), "?")
	return name
}

// untouched: only private places of a killed restore may be there.
func (g target) untouched(ctx context.Context, t *testing.T) {
	t.Helper()
	for name := range g.state(ctx, t) {
		if !strings.Contains(name, "bloom_restore_") {
			t.Errorf("the destination has %s", name)
		}
	}
}

// complete: every record is there, and no private place is left.
func (g target) complete(ctx context.Context, t *testing.T, r *restoreRun) {
	t.Helper()
	for name := range g.state(ctx, t) {
		if strings.Contains(name, "bloom_restore_") {
			t.Errorf("the private place %s is left", name)
		}
	}
	r.compareExact(ctx, t, g)
}

func (g target) backup(ctx context.Context, t *testing.T, version string) []byte {
	t.Helper()
	command := g.bloom.Command(ctx, version, nil, "backup")
	file, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// halfway is a restore that gets its file in parts.
type halfway struct {
	target

	command *exec.Cmd
	input   *os.File
	log     string
	done    chan error
}

func (r *restoreRun) begin(ctx context.Context, t *testing.T, version string, into target, first []byte) *halfway {
	t.Helper()
	h := &halfway{target: into, log: filepath.Join(t.TempDir(), "restore.log"), done: make(chan error, 1)}
	output, err := os.Create(h.log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeIt(t, output.Close) }()
	h.command = h.bloom.Command(ctx, version, nil, "restore", "--yes")
	h.command.Stdout, h.command.Stderr = output, output
	in, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	h.command.Stdin, h.input = in, out
	err = h.command.Start()
	// Without this, a write would wait for ever when the restore has ended.
	closeIt(t, in.Close)
	if err != nil {
		t.Fatal(err)
	}
	go func() { h.done <- h.command.Wait() }()
	if _, err := out.Write(first); err != nil {
		said, _ := os.ReadFile(h.log) //nolint:errcheck // It is only for the message.
		t.Fatalf("the restore ended early: %v: %s", err, said)
	}
	return h
}

// end sends the rest of the file, and then its end.
func (h *halfway) end(t *testing.T, rest []byte) {
	t.Helper()
	_, err := h.input.Write(rest)
	if err = errors.Join(err, h.input.Close()); err != nil {
		t.Fatal(err)
	}
	h.input = nil
}

// said waits until the restore has logged a text.
func (h *halfway) said(ctx context.Context, t *testing.T, text string) {
	t.Helper()
	err := harness.Eventually(ctx, time.Minute, func(context.Context) error {
		log, err := os.ReadFile(h.log)
		if err == nil && !strings.Contains(string(log), text) {
			err = fmt.Errorf("the restore said only %q", log)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// kill ends the restore as a lost machine does.
func (h *halfway) kill(ctx context.Context, t *testing.T) {
	t.Helper()
	if err := h.command.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Fatal(err)
	}
	if h.input != nil {
		closeIt(t, h.input.Close)
	}
	<-h.done //nolint:errcheck // It was killed, or it had just ended.
	if err := records.WaitUnused(ctx, h.database.Driver, h.database.DSN); err != nil {
		t.Fatal(err)
	}
}

// killedWhile kills a restore in one phase. The destination must be as it was.
func (r *restoreRun) killedWhile(ctx context.Context, t *testing.T, phase string) target {
	t.Helper()
	into := r.newTarget(ctx, t, r.source.database.Driver)
	var h *halfway
	switch phase {
	case "it loads":
		h = r.begin(ctx, t, *binary, into, r.file[:len(r.file)*9/10])
		h.said(ctx, t, "adding the records")
		time.Sleep(time.Second) // It adds all records but the last ones, and waits for more.
	case "it upgrades":
		h = r.begin(ctx, t, *later, into, r.file)
		h.end(t, nil)
		h.said(ctx, t, "records restored")
	}
	h.kill(ctx, t)
	into.untouched(ctx, t)
	return into
}

func checkKilled(phase string) func(context.Context, *testing.T, *restoreRun) {
	return func(ctx context.Context, t *testing.T, r *restoreRun) {
		t.Helper()
		again := r.killedWhile(ctx, t, phase)
		again.restore(ctx, t, *binary, r.file)
		again.complete(ctx, t, r)
		for _, version := range []string{*binary, *older} {
			into := r.killedWhile(ctx, t, phase)
			r.ownInstallation(ctx, t, into, version, func() {})
		}
	}
}

// checkInterrupted: an operator presses Ctrl+C while the restore loads, and runs it again.
func checkInterrupted(ctx context.Context, t *testing.T, r *restoreRun) {
	t.Helper()
	into := r.newTarget(ctx, t, r.source.database.Driver)
	h := r.begin(ctx, t, *binary, into, r.file[:len(r.file)*9/10])
	h.said(ctx, t, "adding the records")
	if err := h.command.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := <-h.done; h.command.ProcessState.ExitCode() != 1 {
		t.Errorf("the interrupted restore ended with %v", err)
	}
	closeIt(t, h.input.Close)
	if left := into.state(ctx, t); len(left) != 0 {
		t.Errorf("the interrupted restore left %v", left)
	}
	into.restore(ctx, t, *binary, r.file)
	into.complete(ctx, t, r)
}

// ownInstallation starts a Bloom at the destination. It must get an installation of its
// own, and no restore may take that away.
func (r *restoreRun) ownInstallation(ctx context.Context, t *testing.T, into target, version string, meanwhile func()) {
	t.Helper()
	if err := into.bloom.Start(ctx, version, "BLOOM_BOOTSTRAP_PASSWORD="+ownPassword); err != nil {
		t.Fatal(err)
	}
	signIn := func(when string) {
		t.Helper()
		if _, err := into.bloom.SignIn(ctx, "admin", ownPassword); err != nil {
			t.Errorf("%s, the administrator of the own installation cannot sign in: %v", when, err)
		}
		if _, err := into.bloom.SignIn(ctx, "member", memberPassword); err == nil {
			t.Errorf("%s, somebody from the backup can sign in", when)
		}
	}
	signIn("before the restore")
	meanwhile()
	if code, output := into.run(ctx, t, *binary, nil, r.file, "restore", "--yes"); code != 4 {
		t.Errorf("a restore over an installation ended with %d: %s", code, output)
	}
	signIn("after the restore")
	if err := into.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
}

const ownPassword = "plum-orbit-lantern-47-quiet"

// checkStartMeanwhile: another Bloom starts while the restore loads. The restore must
// then not publish what it built.
func checkStartMeanwhile(ctx context.Context, t *testing.T, r *restoreRun) {
	t.Helper()
	for _, version := range []string{*binary, *older} {
		into := r.newTarget(ctx, t, r.source.database.Driver)
		cut := len(r.file) * 9 / 10
		h := r.begin(ctx, t, *binary, into, r.file[:cut])
		h.said(ctx, t, "adding the records")
		r.ownInstallation(ctx, t, into, version, func() {
			h.end(t, r.file[cut:])
			if err := <-h.done; h.command.ProcessState.ExitCode() != 4 {
				t.Errorf("the restore beside a start ended with %v", err)
			}
		})
	}
}

// checkKilledFinish kills the restore at some moments in its second half. There are only
// two good ends: the whole database, or none.
func checkKilledFinish(ctx context.Context, t *testing.T, r *restoreRun) {
	t.Helper()
	const tries = 5
	engine := r.source.database.Driver
	begun := time.Now()
	r.newTarget(ctx, t, engine).restore(ctx, t, *binary, r.file)
	usual := time.Since(begun)
	unfinished := 0
	for try := range tries {
		into := r.newTarget(ctx, t, engine)
		h := r.begin(ctx, t, *binary, into, r.file)
		h.end(t, nil)
		time.Sleep(usual/2 + usual*time.Duration(try)/(2*tries))
		h.kill(ctx, t)
		if code, _ := into.run(ctx, t, *binary, nil, r.file, "restore", "--yes"); code == 0 {
			unfinished++
		} else if code != 4 {
			t.Errorf("the restore after the kill ended with %d", code)
		}
		r.compareExact(ctx, t, into)
	}
	fmt.Printf("NOTE\t%s: of %d restores that were killed in their second half, %d had published nothing and the others everything\n", engine, tries, unfinished)
}

// checkRestorePair: two restores build at the same time, and only one can publish.
func checkRestorePair(ctx context.Context, t *testing.T, r *restoreRun) {
	t.Helper()
	into := r.newTarget(ctx, t, r.source.database.Driver)
	cut := len(r.file) * 9 / 10
	h := r.begin(ctx, t, *binary, into, r.file[:cut])
	h.said(ctx, t, "adding the records")
	into.restore(ctx, t, *binary, r.file)
	before := into.state(ctx, t)
	h.end(t, r.file[cut:])
	if err := <-h.done; h.command.ProcessState.ExitCode() != 4 {
		t.Errorf("the slower restore ended with %v", err)
	}
	for name, content := range into.state(ctx, t) {
		if before[name] != content {
			t.Errorf("the slower restore changed %s", name)
		}
	}
	into.complete(ctx, t, r)
}

// checkRestoredText: an older version stored the ID of a device with a zero byte, which
// PostgreSQL cannot hold. The restore names the place, and SQLite takes the file.
func checkRestoredText(ctx context.Context, t *testing.T, r *restoreRun) {
	t.Helper()
	s := r.source
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	var err error
	if s.api, err = s.bloom.SignIn(ctx, "admin", harness.OwnerPassword); err != nil {
		t.Fatal(err)
	}
	library, item := s.jellyfin.FirstItem()
	person := s.jellyfin.AddUser("Has an odd device", false)
	s.jellyfin.Play(person, "odd-tv", item)
	s.waitWatches(ctx, t, "now", person)
	if err = s.bloom.Stop(); err != nil {
		t.Fatalf("%v, after a title of the library %s", err, library)
	}
	// This version takes no such ID from a media server any more.
	changed, err := records.Exec(ctx, "sqlite", s.database.DSN, "UPDATE watches SET device_id = device_id || char(0) WHERE device_id = 'odd-tv'")
	if err != nil || changed != 1 {
		t.Fatalf("%d watches have the old ID, %v", changed, err)
	}
	file := s.backupFile(ctx, t, *binary)
	into := r.newTarget(ctx, t, "postgres")
	code, output := into.run(ctx, t, *binary, nil, file, "restore", "--yes")
	if code != 8 || !strings.Contains(output, "table watches, column device_id, record ") {
		t.Errorf("the restore ended with %d: %s", code, output)
	}
	if left := into.state(ctx, t); len(left) != 0 {
		t.Errorf("the refused restore left %v", left)
	}
	r.newTarget(ctx, t, "sqlite").restore(ctx, t, *binary, file)
}

// checkWorksAgain goes on with the source, so that things change after the backup. It
// then stops it, and uses the restored one with two processes.
func checkWorksAgain(ctx context.Context, t *testing.T, r *restoreRun) {
	t.Helper()
	engine := map[string]string{"sqlite": "postgres", "postgres": "sqlite"}[r.source.database.Driver]
	untouched, err := records.Digests(ctx, r.source.database.Driver, r.source.database.DSN, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(untouched, r.want) {
		t.Error("the restores changed the installation from before")
	}
	pending := r.finishAtSource(ctx, t)
	g := r.newTarget(ctx, t, engine)
	g.restore(ctx, t, *binary, r.file)
	second, err := g.bloom.Beside(ctx, g.database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeIt(t, g.bloom.Stop); closeIt(t, second.Stop) })
	if err = errors.Join(g.bloom.Start(ctx, *binary), second.Start(ctx, *binary)); err != nil {
		t.Fatal(err)
	}
	restored := *r.source
	restored.bloom, restored.database = g.bloom, g.database
	if restored.api, err = g.bloom.SignIn(ctx, "admin", harness.OwnerPassword); err != nil {
		t.Fatal(err)
	}
	for _, part := range r.parts {
		part.restored(ctx, t, &restored)
	}
	pending.check(ctx, t, &restored)
	restored.do(ctx, t, http.StatusCreated, "new-after-restore", http.MethodPost, "/accounts",
		object{"username": "after-restore", "password": memberPassword, "role_ids": []string{}}, nil)
	r.checkDownload(ctx, t, &restored)
}

// checkDownload proves OP-17: only the permission for it gives the backup, the security
// log has each try, and the file is one that a restore takes.
func (r *restoreRun) checkDownload(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	var role struct{ ID string }
	s.do(ctx, t, http.StatusCreated, "settings-role", http.MethodPost, "/roles", object{"name": "only settings", "permissions": []string{"admin.settings"}}, &role)
	s.do(ctx, t, http.StatusCreated, "settings-account", http.MethodPost, "/accounts",
		object{"username": "only-settings", "password": memberPassword, "role_ids": []string{role.ID}}, nil)
	for _, name := range []string{"member", "only-settings"} {
		client, err := s.bloom.SignIn(ctx, name, memberPassword)
		if err != nil {
			t.Fatal(err)
		}
		answers(ctx, t, client, http.StatusForbidden, "the backup for "+name, "/backup")
	}
	file, err := s.api.Download(ctx, "/backup")
	if err != nil {
		t.Fatal(err)
	}
	r.newTarget(ctx, t, "sqlite").restore(ctx, t, *binary, file)
	// A script of the operator does the same with a key of its own account.
	if file, err = s.backupScript(ctx, t).Download(ctx, "/backup"); err != nil {
		t.Fatalf("with an API key: %v", err)
	}
	r.newTarget(ctx, t, "sqlite").restore(ctx, t, *binary, file)
	log, err := os.ReadFile(filepath.Join(s.evidence, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	refused, sent := 0, 0
	for line := range strings.Lines(string(log)) {
		if strings.Contains(line, `"resource":"route:backup"`) && strings.Contains(line, `"result":"denied"`) {
			refused++
		}
		if strings.Contains(line, `"action":"backup.download"`) && strings.Contains(line, `"result":"success"`) {
			sent++
		}
	}
	if refused != 2 || sent != 2 {
		t.Errorf("the security log has %d refusals and %d downloads, want 2 and 2", refused, sent)
	}
}

// backupScript has a key of an account that can do nothing else, as the guide describes.
func (s *site) backupScript(ctx context.Context, t *testing.T) *harness.Client {
	t.Helper()
	var role struct{ ID string }
	s.do(ctx, t, http.StatusCreated, "script-role", http.MethodPost, "/roles",
		object{"name": "backup script", "permissions": []string{"admin.backup", "api_keys.manage.own"}}, &role)
	s.do(ctx, t, http.StatusCreated, "script-account", http.MethodPost, "/accounts",
		object{"username": "backup-script", "password": memberPassword, "role_ids": []string{role.ID}}, nil)
	person, err := s.bloom.SignIn(ctx, "backup-script", memberPassword)
	if err != nil {
		t.Fatal(err)
	}
	var key struct{ Key string }
	if err = person.Expect(ctx, http.StatusCreated, "script-key", http.MethodPost, "/me/api-keys", object{"name": "Backup"}, &key); err != nil {
		t.Fatal(err)
	}
	return s.bloom.Holder("X-Api-Key", key.Key)
}
