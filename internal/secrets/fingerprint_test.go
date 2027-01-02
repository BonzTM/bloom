package secrets

import "testing"

func TestFingerprint(t *testing.T) {
	first, err := NewFingerprint([]byte("one key"), "release")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := NewFingerprint([]byte("one key"), "release")        //nolint:errcheck // The same call passed above.
	otherKey, _ := NewFingerprint([]byte("another key"), "release") //nolint:errcheck // As above.
	otherUse, _ := NewFingerprint([]byte("one key"), "other")       //nolint:errcheck // As above.
	want := first("site", "id")
	if again("site", "id") != want || len(want) != 64 {
		t.Errorf("the same text gives %q and %q", want, again("site", "id"))
	}
	for name, got := range map[string]string{
		"another key": otherKey("site", "id"), "another purpose": otherUse("site", "id"), "another text": first("site", "ie"), "another border": first("sitei", "d"),
	} {
		if got == want {
			t.Errorf("%s gives the same fingerprint", name)
		}
	}
	if _, err := NewFingerprint(nil, "release"); err == nil {
		t.Error("no key is accepted")
	}
}
