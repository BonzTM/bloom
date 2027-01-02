package core_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// A download writes its release to the log or into an answer. The sealed link stays out.
func TestTheSealedLinkOfAReleaseStaysHidden(t *testing.T) {
	const sealed = "sealed-link"
	release := core.FoundRelease{Title: "A release", Ref: core.ReleaseRef{SiteID: "site-1", Sealed: core.NewSecretText(sealed)}}
	var log bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&log, nil))
	logger.Info("release", "release", release, "ref", release.Ref)
	slog.New(slog.NewTextHandler(&log, nil)).Info("release", "release", release, "ref", release.Ref)
	answer, err := json.Marshal(release)
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{
		"slog": log.String(), "JSON": string(answer), "error": errors.Join(fmt.Errorf("send %v", release.Ref)).Error(),
		"%v": fmt.Sprintf("%v", release), "%+v": fmt.Sprintf("%+v", release), "%#v": fmt.Sprintf("%#v", release), "%q": fmt.Sprintf("%q", release.Ref), "%x": fmt.Sprintf("%x", release.Ref),
	}
	for name, text := range texts {
		for _, form := range []string{sealed, fmt.Sprintf("%x", sealed), "115 101 97 108 101 100", "c2VhbGVkLWxpbms", "Sealed\":"} {
			if strings.Contains(text, form) {
				t.Errorf("%s has the sealed link: %s", name, text)
			}
		}
	}
	if release.Ref.Sealed.Reveal() != sealed {
		t.Error("the module that opens the link does not get it")
	}
}
