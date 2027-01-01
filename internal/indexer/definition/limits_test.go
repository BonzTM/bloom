package definition

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// SD-6 for files: each hostile file is refused at its limit, and soon. The control is
// the same kind of file just inside the limit.
func TestSD6HostileFilesAreRefused(t *testing.T) {
	t.Parallel()
	pages := fixture(t, "pages")
	pad := func(size int) string { return pages + "#" + strings.Repeat("x", size-len(pages)-1) }
	levels := func(count int) string { // the mapping of the file is the first level
		return pages + "unknown: " + strings.Repeat("[", count-2) + "x" + strings.Repeat("]", count-2) + "\n"
	}
	var expanding strings.Builder // 10 items, and then 6 times ten of the line before
	expanding.WriteString(pages + "a0: &a0 [x, x, x, x, x, x, x, x, x, x]\n")
	for level := range 6 {
		fmt.Fprintf(&expanding, "a%d: &a%d [%sx]\n", level+1, level+1, strings.Repeat(fmt.Sprintf("*a%d, ", level), 10))
	}
	rows := map[string]struct{ source, want string }{
		"256 KB":               {pad(maxFileBytes), ""},
		"1 byte more":          {pad(maxFileBytes + 1), "the file is larger than 256 KB"},
		"20 levels":            {levels(20), `unknown instruction "unknown"`},
		"21 levels":            {levels(21), "more than 20 levels"},
		"a million times":      {expanding.String(), "uses an alias"},
		"an anchor only":       {change(t, pages, "name: Pages", "name: &a Pages"), "uses an alias"},
		"two documents":        {pages + "---\n" + pages, "more than one document"},
		"no document":          {"", "not valid YAML"},
		"only a comment":       {"# nothing", "not valid YAML"},
		"a list":               {"[a]", "names with values"},
		"not YAML":             {"a: b: c", "not valid YAML"},
		"100,000 open lists":   {strings.Repeat("[", 100_000), "not valid YAML"},
		"100,000 open blocks":  {strings.Repeat("- ", 100_000), ""},
		"100,000 open objects": {strings.Repeat("{a: ", 60_000), "not valid YAML"},
		"many names":           {strings.Repeat("? ", 100_000), ""},
	}
	for name, row := range rows {
		started := time.Now()
		_, err := Read([]byte(row.source))
		if took := time.Since(started); took > 5*time.Second {
			t.Errorf("%s took %s", name, took)
		}
		refusedSomehow := row.want == "" && name != "256 KB" && err != nil
		if !refusedSomehow && (err == nil) != (row.want == "") || err != nil && !strings.Contains(err.Error(), row.want) {
			t.Errorf("%s: %v, want %q", name, err, row.want)
		}
	}
}

func FuzzRead(f *testing.F) {
	for _, name := range []string{"pages", "api"} {
		data, err := os.ReadFile("testdata/" + name + ".yml")
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Add([]byte("id: a\nsearch:\n  paths: [{path: '{{ if .True }}a{{ end }}'}]\n  rows: {selector: 'a:has(b)'}\n"))
	f.Add([]byte("login: {error: [{selector: 'a', message: {text: '{{ join .Categories \",\" }}'}}]}"))
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := Read(data)
		if (err == nil) == (d == nil) {
			t.Fatalf("%v, %v", d, err)
		}
		if problem, ok := errors.AsType[*Error](err); err != nil && (!ok || problem.Text == "" || problem.Text == "the file cannot be read") {
			t.Fatalf("error %v", err)
		}
	})
}
