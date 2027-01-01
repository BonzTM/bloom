package core_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

func TestDownloadMark(t *testing.T) {
	t.Parallel()
	first, err := core.NewDownloadMark()
	if err != nil {
		t.Fatal(err)
	}
	second, err := core.NewDownloadMark()
	if err != nil || first == second || !first.Valid() || !second.Valid() {
		t.Fatalf("marks %q and %q, %v", first, second, err)
	}
	a, b := "bloom-"+strings.Repeat("a", 26), "bloom-"+strings.Repeat("b", 26)
	for name, test := range map[string]struct {
		text string
		want string
	}{
		"alone":                    {a, a},
		"at the end of a name":     {"Film 2026 [" + a + "]", a},
		"at the start":             {a + " Film", a},
		"in a path":                {"/complete/Film [" + a + "]/film.mkv", a},
		"twice the same":           {a + " " + a, a},
		"two different ones":       {a + " " + b, ""},
		"none":                     {"Film bloom-2026", ""},
		"cut":                      {"Film [" + a[:30], ""},
		"longer":                   {"Film [" + a + "a]", ""},
		"part of another word":     {"x" + a, ""},
		"with a letter of no mark": {"Film [" + a[:31] + "1]", ""},
		"in capitals":              {strings.ToUpper(a), ""},
		"nothing":                  {"", ""},
	} {
		if got := core.FindDownloadMark(test.text); string(got) != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
	for _, wrong := range []core.DownloadMark{"", "bloom-", core.DownloadMark("[" + a + "]"), core.DownloadMark(a + " ")} {
		if wrong.Valid() {
			t.Errorf("%q is valid", wrong)
		}
	}
}

func TestDownloadClientErrorSaysWhatBloomKnows(t *testing.T) {
	t.Parallel()
	cause := errors.New("cause")
	err := &core.DownloadClientError{
		Kind: core.DownloadClientSABnzbd, Operation: "add", Reason: core.DownloadClientTimeout, Delivery: core.DownloadUncertain, Err: cause,
	}
	if err.Error() != "sabnzbd add: timeout: uncertain" || !errors.Is(err, cause) {
		t.Errorf("error %q", err)
	}
}
