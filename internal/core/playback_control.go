package core

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxSessionMessageBytes bounds a message shown on a playing device.
const MaxSessionMessageBytes = 500

var (
	// ErrPlaybackSessionEnded means the watch no longer plays where it was seen.
	ErrPlaybackSessionEnded = errors.New("playback session ended")
	// ErrPlaybackSessionNotControllable means the player does not accept the command.
	ErrPlaybackSessionNotControllable = errors.New("playback session is not controllable")
)

// PlaybackSessionTarget names one observed session. Adapters confirm that it is
// still live before they act, so a stale view never reaches another playback.
type PlaybackSessionTarget struct {
	SessionID   string
	MediaUserID string
	ItemID      string
}

// Valid reports whether the target can identify one session.
func (t PlaybackSessionTarget) Valid() bool {
	return t.SessionID != "" && t.MediaUserID != "" && t.ItemID != ""
}

// PlaybackSessionController is an optional adapter capability for live sessions.
type PlaybackSessionController interface {
	StopSession(ctx context.Context, target PlaybackSessionTarget) error
	MessageSession(ctx context.Context, target PlaybackSessionTarget, text string) error
}

// ValidSessionMessage reports whether text is one short line safe to display.
func ValidSessionMessage(text string) bool {
	return text != "" && text == strings.TrimSpace(text) && len(text) <= MaxSessionMessageBytes &&
		utf8.ValidString(text) && strings.IndexFunc(text, unicode.IsControl) < 0
}
