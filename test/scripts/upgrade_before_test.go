// Package scripts_test checks the scripts that decide what CI runs.
package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const migrations = "internal/db/migrations/sqlite/"

// repository is a small copy of this one: main, and a change on top of it.
type repository struct {
	t      *testing.T
	folder string
}

func newRepository(t *testing.T) repository {
	t.Helper()
	r := repository{t: t, folder: t.TempDir()}
	script, err := os.ReadFile("../../scripts/verify-upgrade-before.sh")
	if err != nil {
		t.Fatal(err)
	}
	r.initialize()
	r.write("scripts/verify-upgrade-before.sh", string(script))
	r.write("check.sh", "echo \"checked from $BASE_COMMIT\"; exit \"$(cat result)\"\n")
	r.write("result", "0")
	r.write(migrations+"00001_first.sql", "first")
	r.commit()
	r.git("checkout", "-q", "-b", "change")
	return r
}

// initialize makes the repository without its automatic maintenance. That goes on in the
// background after a commit, and changes files while a test or a script works with them.
func (r repository) initialize() {
	r.t.Helper()
	r.git("init", "-q", "-b", "main")
	r.git("config", "maintenance.auto", "false")
	r.git("config", "gc.auto", "0")
}

func (r repository) git(arguments ...string) string {
	r.t.Helper()
	command := exec.CommandContext(r.t.Context(), "git", append([]string{
		"-c", "user.name=test", "-c", "user.email=test@example.test", "-c", "commit.gpgsign=false",
	}, arguments...)...)
	command.Dir = r.folder
	output, err := command.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %q: %v: %s", arguments, err, output)
	}
	return strings.TrimSpace(string(output))
}

func (r repository) write(name, content string) {
	r.t.Helper()
	path := filepath.Join(r.folder, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r repository) commit() {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "change")
}

func (r repository) run(branch string) (string, int) {
	r.t.Helper()
	command := exec.CommandContext(r.t.Context(), "bash", "scripts/verify-upgrade-before.sh", branch)
	command.Dir = r.folder
	command.Env = append(os.Environ(), "CHECK=bash check.sh")
	output, err := command.CombinedOutput()
	if command.ProcessState == nil {
		r.t.Fatal(err)
	}
	return string(output), command.ProcessState.ExitCode()
}

func TestUpgradeFromTheVersionBefore(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		change func(repository)
		branch string // Nothing means main.
		code   int
		// checked tells whether the check ran, from the commit that says is before.
		checked bool
		before  string
		says    string
	}{
		"no migration": {
			change: func(r repository) { r.write("main.go", "package main"); r.commit() },
			says:   "no migration changed since",
		},
		"a new migration": {
			change:  func(r repository) { r.write(migrations+"00002_second.sql", "second"); r.commit() },
			checked: true, before: "main",
		},
		"a migration with a new number": {
			change: func(r repository) {
				r.git("mv", migrations+"00001_first.sql", migrations+"00002_first.sql")
				r.commit()
			},
			checked: true, before: "main",
		},
		"main went on": {
			change: func(r repository) {
				r.write(migrations+"00002_second.sql", "second")
				r.commit()
				r.git("branch", "old-main", "main")
				r.git("checkout", "-q", "main")
				r.write("other.go", "package other")
				r.commit()
				r.git("checkout", "-q", "change")
			},
			checked: true, before: "old-main",
		},
		"the merge that CI checks out": {
			change: func(r repository) {
				r.write(migrations+"00002_second.sql", "second")
				r.commit()
				r.git("checkout", "-q", "main")
				r.write("other.go", "package other")
				r.commit()
				r.git("merge", "-q", "--no-ff", "-m", "merge", "change")
			},
			branch: "HEAD^1", checked: true, before: "HEAD^1",
		},
		"a stacked change is checked against the one below": {
			change: func(r repository) {
				r.write(migrations+"00002_second.sql", "second")
				r.commit()
				r.git("checkout", "-q", "-b", "above")
				r.write(migrations+"00003_third.sql", "third")
				r.commit()
			},
			branch: "change", checked: true, before: "change",
		},
		"a stacked change without a migration of its own": {
			change: func(r repository) {
				r.write(migrations+"00002_second.sql", "second")
				r.commit()
				r.git("checkout", "-q", "-b", "above")
				r.write("main.go", "package main")
				r.commit()
			},
			branch: "change", says: "no migration changed since",
		},
		"the check fails": {
			change: func(r repository) {
				r.write(migrations+"00002_second.sql", "second")
				r.write("result", "1")
				r.commit()
			},
			code: 1, checked: true, before: "main",
		},
		"no common commit": {
			change: func(r repository) {
				r.git("checkout", "-q", "--orphan", "alone")
				r.write("main.go", "package main")
				r.commit()
			},
			code: 2, says: "no common commit",
		},
		"an unknown branch": {branch: "gone", change: func(repository) {}, code: 2, says: "no common commit"},
		"nothing changed":   {change: func(repository) {}, code: 2, says: "no change to check"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepository(t)
			test.change(r)
			branch := test.branch
			if branch == "" {
				branch = "main"
			}
			output, code := r.run(branch)
			if code != test.code || !strings.Contains(output, test.says) {
				t.Errorf("exit %d with %q, want %d with %q", code, output, test.code, test.says)
			}
			if checked := strings.Contains(output, "checked from "); checked != test.checked {
				t.Errorf("the check ran: %t, want %t", checked, test.checked)
			}
			if test.checked && !strings.Contains(output, "checked from "+r.git("rev-parse", test.before)) {
				t.Errorf("checked from another commit than %s: %q", test.before, output)
			}
		})
	}
}
