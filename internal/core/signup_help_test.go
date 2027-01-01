package core_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

func TestNormalizeSignupHelp(t *testing.T) {
	for raw, want := range map[string]string{
		"": "", " \n\t\r\n": "", "a": "a", "\n a\r\nb\rc\td \n": "a\nb\nc\td",
		strings.Repeat("🌸", core.MaxSignupHelpCharacters): strings.Repeat("🌸", core.MaxSignupHelpCharacters),
	} {
		if got, err := core.NormalizeSignupHelp(raw); err != nil || got != want {
			t.Errorf("NormalizeSignupHelp(%.20q) = %.20q, %v; want %.20q", raw, got, err, want)
		}
	}
	for _, raw := range []string{strings.Repeat("a", core.MaxSignupHelpCharacters+1), "a\x00b", "a\x1bb", "a\u0085b", "\xff"} {
		if _, err := core.NormalizeSignupHelp(raw); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("NormalizeSignupHelp(%.20q) error = %v, want ErrInvalidArgument", raw, err)
		}
	}
}
