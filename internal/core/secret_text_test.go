package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestSecretTextShowsItsValueOnlyWhenAsked(t *testing.T) {
	t.Parallel()
	const value = "s3cret-value"
	holder := struct {
		Site string
		Link SecretText
	}{"site.test", NewSecretText(value)}
	var out bytes.Buffer
	slog.New(slog.NewJSONHandler(&out, nil)).Info("m", "link", holder.Link, "holder", holder)
	encoded, err := json.Marshal(holder)
	if err != nil {
		t.Fatal(err)
	}
	out.Write(encoded)
	fmt.Fprintf(&out, "%v %+v %#v %s %q %x", holder, holder, holder, holder.Link, holder.Link, holder.Link)
	if strings.Contains(out.String(), value) || strings.Contains(out.String(), fmt.Sprintf("%x", value)) {
		t.Fatalf("the value is in %s", out.String())
	}
	if !strings.Contains(out.String(), "site.test") || holder.Link.Reveal() != value {
		t.Fatal("control: the other field or the revealed value is missing")
	}
}
