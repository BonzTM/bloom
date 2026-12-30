package jellyfin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/BonzTM/bloom/internal/core"
	jellyfinapi "github.com/BonzTM/bloom/internal/mediaserver/jellyfin/api"
)

var _ core.PlaybackSessionController = (*Client)(nil)

// StopSession ends playback on one device. It is sent once: a retry could reach
// whatever the device started in the meantime.
func (c *Client) StopSession(ctx context.Context, target core.PlaybackSessionTarget) error {
	session, err := c.liveSession(ctx, target)
	if err != nil {
		return err
	}
	if session.NowPlayingItem == nil || uuidString(session.NowPlayingItem.Id) != target.ItemID {
		return core.ErrPlaybackSessionEnded
	}
	if !boolValue(session.SupportsMediaControl) {
		return core.ErrPlaybackSessionNotControllable
	}
	return c.sendSessionCommand(ctx, "stop_session",
		"/Sessions/"+url.PathEscape(target.SessionID)+"/Playing/Stop", nil)
}

// MessageSession shows text on one device until the person dismisses it.
func (c *Client) MessageSession(ctx context.Context, target core.PlaybackSessionTarget, text string) error {
	if !core.ValidSessionMessage(text) {
		return core.ErrInvalidArgument
	}
	session, err := c.liveSession(ctx, target)
	if err != nil {
		return err
	}
	if !supportsMessage(session) {
		return core.ErrPlaybackSessionNotControllable
	}
	body, err := json.Marshal(jellyfinapi.MessageCommand{Text: text})
	if err != nil {
		return fmt.Errorf("encode session message: %w", err)
	}
	return c.sendSessionCommand(ctx, "message_session",
		"/Sessions/"+url.PathEscape(target.SessionID)+"/Message", body)
}

func supportsMessage(session jellyfinapi.SessionInfoDto) bool {
	return boolValue(session.SupportsMediaControl) && session.SupportedCommands != nil &&
		slices.Contains(*session.SupportedCommands, jellyfinapi.DisplayMessage)
}

// liveSession finds the target among the sessions the server reports now.
func (c *Client) liveSession(
	ctx context.Context, target core.PlaybackSessionTarget,
) (jellyfinapi.SessionInfoDto, error) {
	if !target.Valid() {
		return jellyfinapi.SessionInfoDto{}, core.ErrInvalidArgument
	}
	var sessions []jellyfinapi.SessionInfoDto
	path := "/Sessions?activeWithinSeconds=" + strconv.Itoa(sessionsActiveWithinSeconds)
	started, err := c.getJSON(ctx, "list_sessions", path, &sessions)
	if err != nil {
		return jellyfinapi.SessionInfoDto{}, err
	}
	c.observe("list_sessions", "success", started)
	for _, session := range sessions {
		if stringValue(session.Id) == target.SessionID && uuidString(session.UserId) == target.MediaUserID {
			return session, nil
		}
	}
	return jellyfinapi.SessionInfoDto{}, core.ErrPlaybackSessionEnded
}

func (c *Client) sendSessionCommand(ctx context.Context, operation, path string, body []byte) error {
	_, started, err := c.doOnce(ctx, operation, http.MethodPost, path, body)
	if isMediaNotFound(err) {
		return core.ErrPlaybackSessionEnded
	}
	if err != nil {
		return err
	}
	c.observe(operation, "success", started)
	return nil
}
