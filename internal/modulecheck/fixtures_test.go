package modulecheck

import (
	"strings"
	"testing"
	"testing/fstest"
)

// importCase is one file below internal/ with one import.
type importCase struct {
	name, file, imported string
	buildTag             string
}

func (c importCase) tree() fstest.MapFS {
	source := "package fixture\n\nimport _ \"" + bloomModule + "/" + c.imported + "\"\n"
	if c.buildTag != "" {
		source = "//go:build " + c.buildTag + "\n\n" + source
	}
	return fstest.MapFS{c.file: {Data: []byte(source)}}
}

func TestCheckImportsRefuses(t *testing.T) {
	t.Parallel()
	cases := []importCase{
		{name: "another module", file: "invite/a.go", imported: "internal/request"},
		{name: "a subpackage of another module", file: "invite/a.go", imported: "internal/notify/email"},
		{name: "from a subpackage", file: "notify/email/a.go", imported: "internal/request"},
		{name: "behind a build tag", file: "invite/a_test.go", imported: "internal/request", buildTag: "integration"},
		{name: "behind another platform", file: "invite/a_windows.go", imported: "internal/request", buildTag: "windows"},
		{name: "a new package", file: "brandnew/a.go", imported: "internal/request"},
		{name: "a name that starts like a layer", file: "apikeys/a.go", imported: "internal/request"},
		{name: "core imports a module", file: "core/a.go", imported: "internal/request"},
		{name: "core imports a shared package", file: "core/a.go", imported: "internal/telemetry"},
		{name: "a test of core", file: "core/a_test.go", imported: "internal/testutil"},
		{name: "a shared package imports a module", file: "telemetry/a.go", imported: "internal/request"},
		{name: "a store imports a module", file: "db/a.go", imported: "internal/invite"},
		{name: "a module imports the stores", file: "importer/a.go", imported: "internal/db"},
		{name: "a module imports the wiring", file: "invite/a.go", imported: "internal/runtime"},
		{name: "a module imports the transport", file: "invite/a.go", imported: "internal/api/http"},
		{name: "a test without an exception", file: "invite/a_test.go", imported: "internal/db"},
		{name: "test helpers in production code", file: "invite/a.go", imported: "internal/testutil"},
		{name: "a package outside internal", file: "invite/a.go", imported: "pkg/bridge"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			violations, err := checkImports(test.tree())
			if err != nil {
				t.Fatal(err)
			}
			if len(violations) != 1 {
				t.Fatalf("got %d violations, want 1: %q", len(violations), violations)
			}
			for _, part := range []string{"internal/" + test.file, bloomModule + "/" + test.imported, "interface", "internal/core"} {
				if !strings.Contains(violations[0], part) {
					t.Errorf("message %q does not name %q", violations[0], part)
				}
			}
		})
	}
}

func TestCheckImportsAccepts(t *testing.T) {
	t.Parallel()
	cases := []importCase{
		{name: "a subpackage of the same module", file: "notify/a.go", imported: "internal/notify/email"},
		{name: "a sibling in the same module", file: "notify/email/a.go", imported: "internal/notify/httpx"},
		{name: "core", file: "invite/a.go", imported: "internal/core"},
		{name: "a new package imports core", file: "brandnew/a.go", imported: "internal/core"},
		{name: "a shared package imports another", file: "telemetry/a.go", imported: "internal/config"},
		{name: "the rules for outside calls", file: "notify/httpx/a.go", imported: "internal/outbound"},
		{name: "the wiring imports a module", file: "runtime/a.go", imported: "internal/request"},
		{name: "the transport imports a module", file: "api/http/a.go", imported: "internal/request"},
		{name: "test helpers in a test", file: "invite/a_test.go", imported: "internal/testutil"},
		{name: "a test with an exception", file: "importer/a_test.go", imported: "internal/db"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			violations, err := checkImports(test.tree())
			if err != nil || len(violations) != 0 {
				t.Fatalf("got violations %q and error %v, want none", violations, err)
			}
		})
	}
}

func TestCheckImportsFailsWithoutAProof(t *testing.T) {
	t.Parallel()
	cases := map[string]fstest.MapFS{
		"no files":         {},
		"no Bloom imports": {"invite/a.go": {Data: []byte("package invite\n\nimport _ \"errors\"\n")}},
		// The valid file keeps the run from counting as empty.
		"a broken file": {
			"invite/a.go": {Data: []byte("package invite\n\nimport (\n")},
			"invite/b.go": {Data: []byte("package invite\n\nimport _ \"" + bloomModule + "/internal/core\"\n")},
		},
	}
	for name, tree := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if violations, err := checkImports(tree); err == nil {
				t.Fatalf("got violations %q and no error, want an error", violations)
			}
		})
	}
}
