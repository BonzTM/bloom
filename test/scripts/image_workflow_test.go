package scripts_test

import (
	"os"
	"testing"

	"go.yaml.in/yaml/v3"
)

type concurrency struct {
	Group  string
	Cancel bool `yaml:"cancel-in-progress"`
	Queue  string
}

// A release that loses its place is never published, and nobody gets an error. No linter
// knows that.
func TestImageWorkflowSkipsNoRelease(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile("../../.github/workflows/image.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Concurrency concurrency
		Jobs        map[string]struct{ Concurrency concurrency }
	}
	if err = yaml.Unmarshal(content, &workflow); err != nil {
		t.Fatal(err)
	}
	if want := (concurrency{Group: "image-${{ github.ref }}"}); workflow.Concurrency != want {
		t.Errorf("a run has the group %+v, want %+v: main and each tag for themselves, and only the newest of main waits", workflow.Concurrency, want)
	}
	if want := (concurrency{Group: "image-moving-tags", Queue: "max"}); workflow.Jobs["promote"].Concurrency != want {
		t.Errorf("the promotion has the group %+v, want %+v: one for all, and each one that waits is kept", workflow.Jobs["promote"].Concurrency, want)
	}
}
