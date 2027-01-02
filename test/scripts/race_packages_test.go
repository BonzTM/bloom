package scripts_test

import (
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var raceMatrix = regexp.MustCompile(`(?s)\n  race:\n.*?\n        part: \[([^\]]*)\]\n.*?\n      - run: make race-part PART=\$\{\{ matrix\.part \}\}\n`)

func packagesOf(t *testing.T, name string, arguments ...string) []string {
	t.Helper()
	command := exec.CommandContext(t.Context(), name, arguments...)
	command.Dir = "../.."
	output, err := command.Output()
	if err != nil {
		t.Fatalf("%s %q: %v", name, arguments, err)
	}
	return strings.Fields(string(output))
}

// A package that is in no part of CI would never run under the race detector, and nobody
// would see it.
func TestRacePartsOfCIHaveEachPackageOnce(t *testing.T) {
	t.Parallel()
	workflow, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	found := raceMatrix.FindStringSubmatch(string(workflow))
	if found == nil {
		t.Fatal("the job race of ci.yml has no list of parts that it gives to make race-part")
	}
	var covered []string
	for part := range strings.SplitSeq(found[1], ",") {
		packages := packagesOf(t, "scripts/race-packages.sh", strings.TrimSpace(part))
		if len(packages) == 0 {
			t.Errorf("the part %s is empty", part)
		}
		covered = append(covered, packages...)
	}
	all := packagesOf(t, "go", "list", "./...")
	slices.Sort(covered)
	slices.Sort(all)
	if !slices.Equal(covered, all) {
		t.Errorf("the parts have %d packages:\n%s\nwant each of these %d once:\n%s", len(covered), strings.Join(covered, "\n"), len(all), strings.Join(all, "\n"))
	}
}

func TestRacePackagesRefusesAnUnknownPart(t *testing.T) {
	t.Parallel()
	for _, part := range []string{"", "web"} {
		command := exec.CommandContext(t.Context(), "scripts/race-packages.sh", part)
		command.Dir = "../.."
		if output, err := command.CombinedOutput(); err == nil || !strings.Contains(string(output), "usage") {
			t.Errorf("part %q: %v, %s", part, err, output)
		}
	}
}
