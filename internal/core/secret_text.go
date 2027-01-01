package core

import "log/slog"

const redactedText = "[redacted]"

// SecretText is text that is or can hold a credential, such as the link of a
// release with a key in it. Logs, JSON, and fmt show a placeholder.
type SecretText string

// Reveal returns the value, for the call that needs it.
func (s SecretText) Reveal() string { return string(s) }

func (SecretText) String() string { return redactedText }

// GoString keeps the value out of %#v.
func (SecretText) GoString() string { return redactedText }

// LogValue keeps the value out of slog.
func (SecretText) LogValue() slog.Value { return slog.StringValue(redactedText) }

// MarshalText keeps the value out of JSON.
func (SecretText) MarshalText() ([]byte, error) { return []byte(redactedText), nil }
