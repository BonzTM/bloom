package testutil

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// FileTemplate is a file that is made once and copied for each test. It is for a file that
// takes long to make and is always the same, such as a database after its migrations.
type FileTemplate struct {
	content func() ([]byte, error)
}

// NewFileTemplate returns a template that build writes to a path when the first test needs it.
// build closes the file.
func NewFileTemplate(build func(path string) error) *FileTemplate {
	return &FileTemplate{content: sync.OnceValues(func() (_ []byte, err error) {
		folder, err := os.MkdirTemp("", "bloom-template")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(folder)
		path := filepath.Join(folder, "template")
		if err := build(path); err != nil {
			return nil, err
		}
		return os.ReadFile(path)
	})}
}

// Copy writes a copy to a path that only this test uses.
func (f *FileTemplate) Copy(tb testing.TB, path string) {
	tb.Helper()
	content, err := f.content()
	if err != nil {
		tb.Fatalf("make the template: %v", err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		tb.Fatalf("copy the template: %v", err)
	}
}
