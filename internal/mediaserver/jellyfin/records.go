package jellyfin

import (
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/BonzTM/bloom/internal/core"
)

// maxListRecords is more than any list that Bloom asks for.
const maxListRecords = core.MaxPlaybackSessions

// records is a list of an answer. Broken counts the records with a GUID that is text of
// another form. Each other fault fails the whole answer.
type records[T any] struct {
	Usable []T
	Broken int
}

func (r *records[T]) UnmarshalJSON(body []byte) error {
	var list []json.RawMessage
	if err := json.Unmarshal(body, &list); err != nil {
		return err
	}
	if len(list) > maxListRecords {
		return errors.New("the answer has too many records")
	}
	*r = records[T]{Usable: make([]T, 0, len(list))}
	for _, raw := range list {
		var record T
		err := json.Unmarshal(raw, &record)
		switch {
		case err == nil:
			r.Usable = append(r.Usable, record)
		case strings.Contains(err.Error(), "invalid UUID"):
			r.Broken++
		default:
			return err
		}
	}
	return nil
}

// separators counts the commas of an answer outside its texts.
func separators(body []byte) int {
	count, text := 0, false
	for index := 0; index < len(body); index++ {
		switch {
		case text && body[index] == '\\':
			index++
		case body[index] == '"':
			text = !text
		case !text && body[index] == ',':
			count++
		}
	}
	return count
}

// readableID returns an identifier that is certainly the one of the media server, or
// nothing. A repaired one could name something else, and U+FFFD stands for lost bytes.
func readableID(id *string) string {
	text := stringValue(id)
	if len(text) > core.MaxPlaybackDeviceIDBytes || !validHeaderValue(text) || strings.ContainsRune(text, utf8.RuneError) {
		return ""
	}
	return text
}

// SkipLog tells the operator about skipped records, each fault once an hour and without
// its text. The clients of all servers share it, because a client lives for minutes only.
type SkipLog struct {
	logger *slog.Logger
	guard  core.RepeatGuard
}

// NewSkipLog returns a log for the skipped records of every media server.
func NewSkipLog(logger *slog.Logger) *SkipLog { return &SkipLog{logger: logger} }

// logSkipped takes only readable identifiers.
func (c *Client) logSkipped(record, reason, userID, itemID string) {
	if c.skipLog == nil {
		return
	}
	switch c.skipLog.guard.Decide(strings.Join([]string{c.baseURL, record, reason, userID, itemID}, "|"), c.now()) {
	case core.RepeatReport:
		c.skipLog.logger.Warn("media server record skipped", "media_server_url", c.baseURL, "record", record,
			"reason", reason, "media_user_id", userID, "item_id", itemID)
	case core.RepeatMore:
		c.skipLog.logger.Warn("more media server records are skipped than the log names")
	case core.RepeatSilent:
	}
}
