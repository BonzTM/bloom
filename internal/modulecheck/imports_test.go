// Package modulecheck holds the import check of ADR 0012: a module never
// imports another module. It has no production code.
package modulecheck

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	bloomModule = "github.com/BonzTM/bloom"
	corePackage = "core"
	testHelpers = "testutil"
)

// The names below are directories in internal/. A package that no list names is
// a module: it may import its own subtree and the shared packages, nothing else.
var (
	// sharedPackages are open to every module. They follow the rule of a module
	// themselves, so they can import only each other. Core imports nothing.
	sharedPackages = []string{corePackage, "config", "outbound", "secrets", "telemetry"}

	// compositionLayers may import every package.
	compositionLayers = []string{
		"runtime", // wires the modules, the adapters and the stores by hand
		"api",     // translates HTTP into calls of the modules
	}

	// testImports are the further packages that only the _test.go files of a
	// package may import. Every test may also import testutil.
	testImports = map[string][]string{
		// The worker lease and the import's memory limit need a real database.
		"catalog":  {"db"},
		"importer": {"db"},
		// A changed exclusion must empty the cache of the real statistics service.
		"exclusion": {"stats"},
		// The parity suite runs these against both real databases.
		"db": {"accountmedia", "backup", "calendar", "fulfilment", "importer", "indexer", "invite", "metadata", "notify", "playback", "userlock"},
	}
)

func TestModuleImports(t *testing.T) {
	t.Parallel()
	violations, err := checkImports(os.DirFS(".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, violation := range violations {
		t.Error(violation)
	}
}

// checkImports reads the tree of internal/ and describes each forbidden import.
// It parses every Go file, whatever its build tags are.
func checkImports(internal fs.FS) ([]string, error) {
	var violations []string
	bloomImports := 0
	err := fs.WalkDir(internal, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || path.Ext(name) != ".go" {
			return err
		}
		imports, err := bloomImportsOf(internal, name)
		bloomImports += len(imports)
		for _, imported := range imports {
			if !allowed(name, imported) {
				violations = append(violations, describe(name, imported))
			}
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read the imports: %w", err)
	}
	if bloomImports == 0 {
		return nil, errors.New("found no import of " + bloomModule + ", so nothing was checked")
	}
	return violations, nil
}

// bloomImportsOf lists the imports of one file that belong to this repository.
func bloomImportsOf(internal fs.FS, name string) ([]string, error) {
	source, err := fs.ReadFile(internal, name)
	if err != nil {
		return nil, err
	}
	file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	var imports []string
	for _, spec := range file.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: import %s: %w", name, spec.Path.Value, err)
		}
		if strings.HasPrefix(imported+"/", bloomModule+"/") {
			imports = append(imports, imported)
		}
	}
	return imports, nil
}

func allowed(name, imported string) bool {
	from := topDirectory(path.Dir(name))
	below, isInternal := strings.CutPrefix(imported, bloomModule+"/internal/")
	to := topDirectory(below)
	switch {
	case slices.Contains(compositionLayers, from):
		return true
	case !isInternal:
		return false
	case from == to:
		return true
	case from == corePackage:
		return false
	case slices.Contains(sharedPackages, to):
		return true
	}
	return strings.HasSuffix(name, "_test.go") &&
		(to == testHelpers || slices.Contains(testImports[from], to))
}

func topDirectory(directory string) string {
	top, _, _ := strings.Cut(directory, "/")
	return top
}

func describe(name, imported string) string {
	return fmt.Sprintf("internal/%s must not import %s (ADR 0012). "+
		"Declare the interface that it needs in internal/core, and connect the implementation in internal/runtime.",
		name, imported)
}
