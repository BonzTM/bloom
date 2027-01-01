package core

import (
	"log/slog"
	"unique"
)

const redactedText = "[redacted]"

// SecretText is text that is or can hold a credential, such as the link of a
// release with a key in it. Logs, JSON, and fmt show a placeholder. Two values can
// be compared, and the zero value is no text.
//
// The value is behind a handle and not in the struct. fmt cannot call the methods
// of an unexported field, and prints its content instead: here that is an address.
type SecretText struct {
	value unique.Handle[string]
}

// NewSecretText hides value.
func NewSecretText(value string) SecretText {
	if value == "" {
		return SecretText{}
	}
	return SecretText{value: unique.Make(value)}
}

// Reveal returns the value, for the call that needs it.
func (s SecretText) Reveal() string {
	if s == (SecretText{}) {
		return ""
	}
	return s.value.Value()
}

func (SecretText) String() string { return redactedText }

// GoString keeps the value out of %#v.
func (SecretText) GoString() string { return redactedText }

// LogValue keeps the value out of slog.
func (SecretText) LogValue() slog.Value { return slog.StringValue(redactedText) }

// MarshalText keeps the value out of JSON.
func (SecretText) MarshalText() ([]byte, error) { return []byte(redactedText), nil }
