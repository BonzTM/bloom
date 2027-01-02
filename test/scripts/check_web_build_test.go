package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const webBuild = "internal/api/web/dist/index.html"

// newWebRepository has the files of web/ that matter, as they are after a checkout.
func newWebRepository(t *testing.T) repository {
	t.Helper()
	script, err := os.ReadFile("../../scripts/check-web-build.sh")
	if err != nil {
		t.Fatal(err)
	}
	r := repository{t: t, folder: t.TempDir()}
	r.initialize()
	r.write("scripts/check-web-build.sh", string(script))
	r.write(".gitignore", "/internal/api/web/dist/\nnode_modules/\n")
	for _, name := range []string{
		"web/index.html", "web/package.json", "web/package-lock.json", "web/vite.config.ts", "web/tsconfig.json",
		"web/public/bloom.svg", "web/scripts/postbuild.mjs", "web/src/main.tsx", "web/src/app/old.tsx", "web/eslint.config.mjs",
	} {
		r.write(name, "first")
	}
	r.commit()
	return r
}

// age gives every file of the work the time of an hour ago, as if it was done then. The folder
// of Git is not part of it.
func (r repository) age() {
	r.t.Helper()
	before := time.Now().Add(-time.Hour)
	err := filepath.WalkDir(r.folder, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		return os.Chtimes(path, before, before)
	})
	if err != nil {
		r.t.Fatal(err)
	}
}

func (r repository) checkWebBuild() (string, int) {
	r.t.Helper()
	command := exec.CommandContext(r.t.Context(), "bash", filepath.Join(r.folder, "scripts/check-web-build.sh"))
	output, err := command.CombinedOutput()
	if command.ProcessState == nil {
		r.t.Fatal(err)
	}
	return string(output), command.ProcessState.ExitCode()
}

func TestCheckWebBuild(t *testing.T) {
	t.Parallel()
	changed := func(name string) func(repository) { return func(r repository) { r.write(name, "second") } }
	for name, test := range map[string]struct {
		change  func(repository) // after the build
		unbuilt bool
		names   string // the newer file, or nothing for a build that can be used
	}{
		"nothing changed":     {change: func(repository) {}},
		"no build":            {change: func(repository) {}, unbuilt: true},
		"a source":            {change: changed("web/src/app/old.tsx"), names: "web/src/app/old.tsx"},
		"the page":            {change: changed("web/index.html"), names: "web/index.html"},
		"the lockfile":        {change: changed("web/package-lock.json"), names: "web/package-lock.json"},
		"the build config":    {change: changed("web/vite.config.ts"), names: "web/vite.config.ts"},
		"the compiler config": {change: changed("web/tsconfig.json"), names: "web/tsconfig.json"},
		"a public file":       {change: changed("web/public/bloom.svg"), names: "web/public/bloom.svg"},
		"the last build step": {change: changed("web/scripts/postbuild.mjs"), names: "web/scripts/postbuild.mjs"},
		"a file that nobody knows yet": {
			change: changed("web/.env"), names: "web/.env",
		},
		"a source that is gone": {
			change: func(r repository) { r.git("rm", "-q", "web/src/app/old.tsx") },
			names:  "web/src",
		},
		"another commit": {
			change: func(r repository) { r.git("switch", "-q", "other") }, names: "web/src/main.tsx",
		},
		"the packages of npm": {change: changed("web/node_modules/react/index.js")},
		"the linter":          {change: changed("web/eslint.config.mjs")},
		"the server":          {change: changed("internal/api/web/embed.go")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newWebRepository(t)
			r.git("switch", "-q", "-c", "other")
			r.write("web/src/main.tsx", "other")
			r.commit()
			r.git("switch", "-q", "main")
			if !test.unbuilt {
				r.write(webBuild, "built")
			}
			r.age()
			test.change(r)
			output, code := r.checkWebBuild()
			if !test.unbuilt && test.names == "" {
				if code != 0 || output != "" {
					t.Errorf("a good build is refused with %d: %s", code, output)
				}
				return
			}
			wanted := "no frontend build"
			if !test.unbuilt {
				wanted = "older than " + test.names
			}
			if code != 1 || !strings.Contains(output, wanted) || !strings.Contains(output, "run: make web-ci web-build") {
				t.Errorf("code %d: %s; want 1, %q and the hint", code, output, wanted)
			}
		})
	}
}

// Both checks that build Bloom ask the same script. They stop before they start anything.
func TestChecksRefuseAnOldWebBuild(t *testing.T) {
	t.Parallel()
	for _, script := range []string{"verify-runtime.sh", "verify-workers.sh"} {
		t.Run(script, func(t *testing.T) {
			t.Parallel()
			content, err := os.ReadFile("../../scripts/" + script)
			if err != nil {
				t.Fatal(err)
			}
			r := newWebRepository(t)
			r.write("scripts/"+script, string(content))
			if err = os.Chmod(filepath.Join(r.folder, "scripts/check-web-build.sh"), 0o700); err != nil {
				t.Fatal(err)
			}
			r.write(webBuild, "built")
			r.age()
			r.write("web/src/main.tsx", "second")
			command := exec.CommandContext(t.Context(), "bash", filepath.Join(r.folder, "scripts", script))
			command.Env = append(os.Environ(), "TMPDIR="+t.TempDir(), "BLOOM_BIN=", "EVIDENCE_DIR=")
			output, err := command.CombinedOutput()
			if err == nil || !strings.Contains(string(output), "older than web/src/main.tsx; run: make web-ci web-build") {
				t.Errorf("%v: %s", err, output)
			}
		})
	}
}
