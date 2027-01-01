package core

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxSignupHelpCharacters bounds the help text of one media server.
const MaxSignupHelpCharacters = 10_000

// SignupHelp is what an operator tells the people of one media server.
type SignupHelp struct {
	MediaServerName string
	// MediaServerURL is the address people open, or empty when none is set.
	MediaServerURL string
	// Text is the operator's help, or empty when there is none. It is untrusted
	// markup: only the web app gives it a form, and it never becomes HTML.
	Text string
}

// SignupHelpStore keeps one help text for each media server.
type SignupHelpStore interface {
	GetSignupHelp(ctx context.Context, mediaServerID string) (SignupHelp, error)
	SetSignupHelp(ctx context.Context, mediaServerID, text string, at time.Time) error
}

// NormalizeSignupHelp validates a help text and gives it one form of line break
// and no surrounding whitespace. Whitespace alone is no text.
func NormalizeSignupHelp(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", fmt.Errorf("signup help: %w", ErrInvalidArgument)
	}
	text := strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(raw))
	if utf8.RuneCountInString(text) > MaxSignupHelpCharacters || strings.ContainsFunc(text, forbiddenInHelp) {
		return "", fmt.Errorf("signup help: %w", ErrInvalidArgument)
	}
	return text, nil
}

func forbiddenInHelp(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }
