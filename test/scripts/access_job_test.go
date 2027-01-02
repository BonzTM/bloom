package scripts_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The job access and the job runtime are the two parts of make verify-workers. A part that no job
// runs, or that verify does not wait for, would be missing without a sign.
func TestCIRunsBothPartsOfVerifyWorkers(t *testing.T) {
	t.Parallel()
	workflow, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	for job, target := range map[string]string{"access": "verify-access", "runtime": "verify-workers-without-access"} {
		_, rest, found := strings.Cut(string(workflow), "\n  "+job+":\n")
		if next := regexp.MustCompile(`\n  [a-z]+:\n`).FindStringIndex(rest); next != nil {
			rest = rest[:next[0]]
		}
		if !found || !regexp.MustCompile(`\n      - run: make `+target+`( #.*)?\n`).MatchString(rest) {
			t.Errorf("the job %s does not run make %s", job, target)
		}
		if !regexp.MustCompile(`\n    needs: \[(?:[a-z]+, )*` + job + `[,\]]`).Match(workflow) {
			t.Errorf("verify does not need the job %s", job)
		}
	}
	script, err := os.ReadFile("../../scripts/verify-workers.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, option := range []string{`--without-access) options+=(-test.skip="$access_checks")`, `access) options+=(-test.run="$access_checks")`} {
		if !strings.Contains(string(script), option) {
			t.Errorf("verify-workers.sh has no %q, so the two parts can miss a check or run it twice", option)
		}
	}
}
