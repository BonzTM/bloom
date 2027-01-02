package testutil_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/BonzTM/bloom/internal/testutil"
)

func TestEachTestHasItsOwnCopyOfATemplate(t *testing.T) {
	t.Parallel()
	builds := 0
	template := testutil.NewFileTemplate(func(path string) error {
		builds++
		return os.WriteFile(path, []byte("empty"), 0o600)
	})
	first, second := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	template.Copy(t, first)
	if err := os.WriteFile(first, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	template.Copy(t, second)
	if content, err := os.ReadFile(second); err != nil || string(content) != "empty" || builds != 1 {
		t.Errorf("the second copy is %q, %v after %d builds, want the template after one", content, err, builds)
	}
}

// failure records the end of a test that must fail.
type failure struct {
	testing.TB

	failed bool
}

func (f *failure) Helper()               {}
func (f *failure) Fatalf(string, ...any) { f.failed = true; panic(f) }

func TestATemplateThatFailsEndsEachTest(t *testing.T) {
	t.Parallel()
	template := testutil.NewFileTemplate(func(string) error { return errors.New("no disk") })
	for range 2 {
		test := &failure{TB: t}
		func() {
			defer func() {
				if recover() == nil {
					t.Error("the test did not end at once")
				}
			}()
			template.Copy(test, filepath.Join(t.TempDir(), "a"))
		}()
		if !test.failed {
			t.Error("a test goes on without its file")
		}
	}
}
