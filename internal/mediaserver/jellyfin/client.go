// Package jellyfin implements Bloom's Jellyfin media-server adapter.
package jellyfin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	openapi_types "github.com/oapi-codegen/runtime/types"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/BonzTM/bloom/internal/core"
	jellyfinapi "github.com/BonzTM/bloom/internal/mediaserver/jellyfin/api"
)

const (
	// maxResponseBytes leaves room for a list in which one text is far too long.
	maxResponseBytes = 8 << 20
	// maxResponseValues bounds what an answer of this size can unpack to.
	maxResponseValues           = 1 << 18
	maxSessionMediaStreams      = 256
	defaultTimeout              = 10 * time.Second
	sessionsActiveWithinSeconds = 60
)

// Observer records outbound request and retry outcomes with finite labels.
type Observer interface {
	ObserveMediaServerRequest(kind, operation, outcome string, seconds float64)
	ObserveMediaServerRetry(kind, operation, outcome string)
	IncPlaybackSessionSkipped(kind, reason string)
}

// Config is the closed Jellyfin client configuration.
type Config struct {
	BaseURL       string
	APIKey        string
	Version       string
	DeviceID      string
	AllowInsecure bool
	CallTimeout   time.Duration
	HTTPClient    *http.Client
	Observer      Observer
	// SkipLog reports the records that Bloom cannot use. Without one, nothing does.
	SkipLog *SkipLog
}

// Client is a reusable, concurrency-safe Jellyfin API client.
type Client struct {
	baseURL       string
	authorization string
	// signInAuthorization identifies Bloom without a token, for requests that
	// check another person's password.
	signInAuthorization string
	httpClient          *http.Client
	observer            Observer
	skipLog             *SkipLog
	callTimeout         time.Duration
	sleep               func(context.Context, time.Duration) error
	randomInt64N        func(int64) int64
	now                 func() time.Time
}

var (
	_ core.MediaServerAdapter        = (*Client)(nil)
	_ core.MediaUserProvisioner      = (*Client)(nil)
	_ core.MediaUserDirectory        = (*Client)(nil)
	_ core.MediaUserPasswordSetter   = (*Client)(nil)
	_ core.MediaUserLookup           = (*Client)(nil)
	_ core.MediaUserIDLookup         = (*Client)(nil)
	_ core.MediaUserLister           = (*Client)(nil)
	_ core.MediaUserStatusReader     = (*Client)(nil)
	_ core.MediaUserPasswordVerifier = (*Client)(nil)
	_ core.MediaAvailabilityLookup   = (*Client)(nil)
	_ core.LibraryResolver           = (*Client)(nil)
	_ core.MediaItemImageReader      = (*Client)(nil)
	_ core.PlaybackReportingReader   = (*Client)(nil)
)

// New validates cfg and returns a bounded Jellyfin client.
func New(cfg Config) (*Client, error) {
	baseURL, err := core.ValidateMediaServerURL(cfg.BaseURL, cfg.AllowInsecure)
	if err != nil || !validConfig(cfg) {
		return nil, fmt.Errorf("jellyfin client config: %w", core.ErrInvalidArgument)
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	if cfg.CallTimeout <= 0 {
		cfg.CallTimeout = defaultTimeout
	}
	httpClient := configuredHTTPClient(cfg.HTTPClient, cfg.CallTimeout)
	return &Client{
		baseURL: baseURL, authorization: authorizationHeader(cfg),
		signInAuthorization: signInAuthorizationHeader(cfg), httpClient: httpClient,
		observer: cfg.Observer, skipLog: cfg.SkipLog, callTimeout: cfg.CallTimeout,
		sleep: sleepContext, randomInt64N: rand.Int64N, now: time.Now,
	}, nil
}

func validConfig(cfg Config) bool {
	return cfg.APIKey != "" && validHeaderValue(cfg.APIKey) &&
		validHeaderValue(cfg.Version) && core.ValidID(cfg.DeviceID)
}

func configuredHTTPClient(input *http.Client, timeout time.Duration) *http.Client {
	if input == nil {
		input = newHTTPClient(timeout)
	}
	client := *input
	transport := client.Transport
	if transport == nil {
		transport = newSafeTransport()
	}
	client.Transport = otelhttp.NewTransport(transport)
	client.Timeout = timeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

func authorizationHeader(cfg Config) string {
	return `MediaBrowser Client="` + encodeHeaderValue("bloom") +
		`", Device="` + encodeHeaderValue("bloom-server") +
		`", DeviceId="` + encodeHeaderValue(cfg.DeviceID) +
		`", Version="` + encodeHeaderValue(cfg.Version) +
		`", Token="` + encodeHeaderValue(cfg.APIKey) + `"`
}

// signInAuthorizationHeader uses its own device id. Jellyfin ends every session
// of a device when its token is released, and that must not touch the sessions
// of Bloom's API key.
func signInAuthorizationHeader(cfg Config) string {
	return `MediaBrowser Client="` + encodeHeaderValue("bloom") +
		`", Device="` + encodeHeaderValue("bloom-sign-in") +
		`", DeviceId="` + encodeHeaderValue(cfg.DeviceID+"-sign-in") +
		`", Version="` + encodeHeaderValue(cfg.Version) + `"`
}

func encodeHeaderValue(value string) string {
	return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}

func validHeaderValue(value string) bool {
	return strings.IndexFunc(value, unicode.IsControl) < 0
}

// Probe verifies the credential and returns the Jellyfin server identity.
func (c *Client) Probe(ctx context.Context) (core.ServerInfo, error) {
	var dto jellyfinapi.SystemInfo
	started, err := c.getJSON(ctx, "probe", "/System/Info", &dto)
	if err != nil {
		return core.ServerInfo{}, err
	}
	if dto.ServerName == nil || dto.Version == nil || dto.Id == nil ||
		*dto.ServerName == "" || *dto.Version == "" || *dto.Id == "" {
		c.observe("probe", "malformed", started)
		return core.ServerInfo{}, mediaError("probe", core.MediaServerMalformed, errors.New("missing server identity"))
	}
	c.observe("probe", "success", started)
	return core.ServerInfo{Name: *dto.ServerName, Version: *dto.Version, ID: *dto.Id}, nil
}

// ListLibraries returns at most 256 configured Jellyfin virtual folders.
func (c *Client) ListLibraries(ctx context.Context) ([]core.Library, error) {
	var dto []jellyfinapi.VirtualFolderInfo
	started, err := c.getJSON(ctx, "list_libraries", "/Library/VirtualFolders", &dto)
	if err != nil {
		return nil, err
	}
	libraries, err := mapLibraries(dto)
	if err != nil {
		c.observe("list_libraries", "malformed", started)
		return nil, err
	}
	c.observe("list_libraries", "success", started)
	return libraries, nil
}

// CreateUser creates one Jellyfin user. POST /Users/New is not idempotent and
// is deliberately attempted once even when the response is unavailable.
func (c *Client) CreateUser(ctx context.Context, name, password string) (core.MediaUser, error) {
	request := jellyfinapi.CreateUserByName{Name: name, Password: &password}
	body, err := json.Marshal(request) //nolint:gosec // Required one-use upstream credential body; cleared below.
	if err != nil {
		return core.MediaUser{}, mediaError("create_user", core.MediaServerMalformed, err)
	}
	defer clear(body)
	response, started, err := c.doOnce(ctx, "create_user", http.MethodPost, "/Users/New", body)
	if err != nil {
		return c.reconcileAmbiguousCreate(ctx, name, err)
	}
	var dto jellyfinapi.UserDto
	if err := json.Unmarshal(response, &dto); err != nil || dto.Id == nil || dto.Name == nil || *dto.Name == "" {
		c.observe("create_user", "malformed", started)
		malformed := mediaError("create_user", core.MediaServerMalformed, errors.New("missing user identity"))
		return c.reconcileAmbiguousCreate(ctx, name, malformed)
	}
	c.observe("create_user", "success", started)
	return core.MediaUser{ID: dto.Id.String(), Name: *dto.Name, Created: true}, nil
}

func (c *Client) reconcileAmbiguousCreate(ctx context.Context, name string, createErr error) (core.MediaUser, error) {
	if !ambiguousCreateError(createErr) {
		return core.MediaUser{}, createErr
	}
	lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.callTimeout)
	defer cancel()
	user, found, err := c.FindUserByName(lookupCtx, name)
	if errors.Is(err, core.ErrMediaUserAmbiguous) {
		return core.MediaUser{}, errors.Join(core.ErrMediaUserCreateAmbiguous, createErr, err)
	}
	if err != nil {
		// Nobody knows yet whether the user exists. A later look at the list can tell.
		return core.MediaUser{}, errors.Join(createErr, core.ErrMediaUserCreateUnsettled, err)
	}
	if found {
		return user, errors.Join(core.ErrMediaUserCreateAmbiguous, createErr)
	}
	if createMayStillRun(createErr) {
		return core.MediaUser{}, errors.Join(createErr, core.ErrMediaUserCreateUnsettled)
	}
	return core.MediaUser{}, createErr
}

// createMayStillRun reports a request that reached the media server, or may have,
// and got no answer from it. A gateway that gave up says nothing about the server
// behind it.
func createMayStillRun(err error) bool {
	if answer, ok := errors.AsType[*retryAfterError](err); ok {
		return answer.status == http.StatusBadGateway || answer.status == http.StatusGatewayTimeout
	}
	mediaErr, ok := errors.AsType[*core.MediaServerError](err)
	if !ok || mediaErr.Kind != core.MediaServerUnavailable || mediaErr.Err == nil || terminalTLSError(mediaErr.Err) {
		return false
	}
	connection, ok := errors.AsType[*net.OpError](mediaErr.Err)
	return !ok || connection.Op != "dial"
}

func ambiguousCreateError(err error) bool {
	var mediaErr *core.MediaServerError
	return errors.As(err, &mediaErr) &&
		(mediaErr.Kind == core.MediaServerUnavailable || mediaErr.Kind == core.MediaServerMalformed)
}

// FindUserByName returns the exact-case Jellyfin user with name.
func (c *Client) FindUserByName(ctx context.Context, name string) (core.MediaUser, bool, error) {
	if name == "" || len(name) > core.MaxMediaUsernameBytes {
		return core.MediaUser{}, false, core.ErrInvalidArgument
	}
	return c.findUser(ctx, name, true)
}

// FindUserByID verifies one Jellyfin user identifier and returns its current username.
func (c *Client) FindUserByID(ctx context.Context, id string) (core.MediaUser, bool, error) {
	if !core.ValidAccountMediaUserID(id) {
		return core.MediaUser{}, false, core.ErrInvalidArgument
	}
	return c.findUser(ctx, id, false)
}

// ListUsers returns the bounded identities visible to the configured credential.
func (c *Client) ListUsers(ctx context.Context) ([]core.MediaUser, error) {
	users, started, err := c.fetchUsers(ctx)
	if err != nil {
		return nil, err
	}
	c.observe("list_users", "success", started)
	return users.Present(), nil
}

func (c *Client) findUser(ctx context.Context, value string, byName bool) (core.MediaUser, bool, error) {
	users, started, err := c.fetchUsers(ctx)
	if err != nil {
		return core.MediaUser{}, false, err
	}
	var match core.MediaUser
	found := false
	ambiguous := false
	for _, user := range users.Present() {
		matches := user.ID == value
		if byName {
			matches = user.Name == value
		}
		if !matches {
			continue
		}
		if found && byName {
			ambiguous = true
			continue
		}
		if !found {
			match, found = user, true
		}
	}
	if ambiguous {
		c.observe("list_users", "malformed", started)
		return core.MediaUser{}, false, core.ErrMediaUserAmbiguous
	}
	if !users.Complete() && (byName || !found) {
		// A skipped user can be the wanted one, or a second one with the same name.
		c.observe("list_users", "malformed", started)
		return core.MediaUser{}, false, mediaError("list_users", core.MediaServerMalformed, errInvalidUser)
	}
	c.observe("list_users", "success", started)
	return match, found, nil
}

func (c *Client) fetchUsers(ctx context.Context) (core.Listing[core.MediaUser], time.Time, error) {
	var users core.Listing[core.MediaUser]
	var dto records[jellyfinapi.UserDto]
	started, err := c.getJSON(ctx, "list_users", "/Users", &dto)
	if err != nil {
		return users, time.Time{}, err
	}
	users, err = c.mapUsers(dto)
	if err != nil {
		c.observe("list_users", "malformed", started)
		return users, time.Time{}, err
	}
	return users, started, nil
}

// ListSessions returns active Jellyfin sessions that have a now-playing item.
// It skips and counts a session Bloom cannot use, so one bad session does not
// hide every other user's playback. The caller must not end the watch of a skipped one.
func (c *Client) ListSessions(ctx context.Context) (core.Listing[core.PlaybackSession], error) {
	var none core.Listing[core.PlaybackSession]
	var dto records[jellyfinapi.SessionInfoDto]
	path := "/Sessions?activeWithinSeconds=" + strconv.Itoa(sessionsActiveWithinSeconds)
	started, err := c.getJSON(ctx, "list_sessions", path, &dto)
	if err != nil {
		return none, err
	}
	sessions, skipped, err := mapSessions(dto.Usable)
	if err != nil {
		c.observe("list_sessions", "malformed", started)
		return none, err
	}
	for range dto.Broken {
		skipped = append(skipped, skippedSession{reason: skipInvalidIdentity})
	}
	c.observe("list_sessions", "success", started)
	return core.NewListing(sessions, c.reportSkippedSessions(skipped)), nil
}

// ResolveLibrary returns the collection-folder ancestor for one item.
func (c *Client) ResolveLibrary(ctx context.Context, itemID string) (core.Library, bool, error) {
	if !core.ValidLibraryID(itemID) {
		return core.Library{}, false, core.ErrInvalidArgument
	}
	var ancestors []jellyfinapi.BaseItemDto
	path := "/Items/" + url.PathEscape(itemID) + "/Ancestors"
	started, err := c.getJSON(ctx, "resolve_library", path, &ancestors)
	if err != nil {
		if isMediaNotFound(err) {
			return core.Library{}, false, nil
		}
		return core.Library{}, false, err
	}
	if len(ancestors) > core.MaxMediaServerLibraries {
		c.observe("resolve_library", "malformed", started)
		return core.Library{}, false, mediaError("resolve_library", core.MediaServerMalformed,
			errors.New("ancestor count exceeds limit"))
	}
	for _, ancestor := range ancestors {
		if ancestor.Type == nil || string(*ancestor.Type) != string(jellyfinapi.BaseItemKindCollectionFolder) {
			continue
		}
		library := core.Library{ID: uuidString(ancestor.Id), Name: core.DisplayText(stringValue(ancestor.Name))}
		if !library.Valid() {
			c.observe("resolve_library", "malformed", started)
			return core.Library{}, false, mediaError("resolve_library", core.MediaServerMalformed,
				errors.New("collection folder is missing identity"))
		}
		c.observe("resolve_library", "success", started)
		return library, true, nil
	}
	c.observe("resolve_library", "success", started)
	return core.Library{}, false, nil
}

func uuidString(value *openapi_types.UUID) string {
	if value == nil {
		return ""
	}
	return value.String()
}

// Capabilities returns Jellyfin's known optional-operation support.
func (*Client) Capabilities() core.Capabilities {
	return core.Capabilities{CreateUserWithPassword: true, SetPassword: true, QuickConnectApproval: true, ProviderIDLookup: true, ControlSessions: true, ManageUsers: true}
}

// CloseIdleConnections releases pooled HTTP connections owned by this client.
func (c *Client) CloseIdleConnections() { c.httpClient.CloseIdleConnections() }

func mapLibraries(folders []jellyfinapi.VirtualFolderInfo) ([]core.Library, error) {
	if len(folders) > core.MaxMediaServerLibraries {
		return nil, mediaError("list_libraries", core.MediaServerMalformed, errors.New("library count exceeds limit"))
	}
	libraries := make([]core.Library, 0, len(folders))
	for _, folder := range folders {
		if folder.ItemId == nil || folder.Name == nil || *folder.ItemId == "" || *folder.Name == "" {
			return nil, mediaError("list_libraries", core.MediaServerMalformed, errors.New("missing library identity"))
		}
		libraryType := ""
		if folder.CollectionType != nil {
			libraryType = string(*folder.CollectionType)
		}
		libraries = append(libraries, core.Library{ID: *folder.ItemId, Name: core.DisplayText(*folder.Name), Type: libraryType})
	}
	return libraries, nil
}

var errInvalidUser = errors.New("invalid user identity")

// mapUsers skips a user with an identifier that Bloom cannot use. The name is one too:
// Bloom signs people in and links them by it. It fails when it can use nobody.
func (c *Client) mapUsers(values records[jellyfinapi.UserDto]) (core.Listing[core.MediaUser], error) {
	invalid := func(err error) (core.Listing[core.MediaUser], error) {
		return core.Listing[core.MediaUser]{}, mediaError("list_users", core.MediaServerMalformed, err)
	}
	if len(values.Usable)+values.Broken > core.MaxMediaServerUsers {
		return invalid(errors.New("user count exceeds limit"))
	}
	users, unusable := make([]core.MediaUser, 0, len(values.Usable)), make([]core.MediaUser, values.Broken)
	for _, value := range values.Usable {
		user := core.MediaUser{ID: uuidString(value.Id), Name: usableName(value)}
		if user.ID == "" || stringValue(value.Name) == "" {
			return invalid(errInvalidUser)
		}
		if user.Name == "" {
			unusable = append(unusable, user)
			continue
		}
		users = append(users, user)
	}
	if len(users) == 0 && len(unusable) > 0 {
		return invalid(errInvalidUser)
	}
	for _, user := range unusable {
		c.logSkipped("user", skipInvalidIdentity, user.ID, "")
	}
	return core.NewListing(users, unusable), nil
}

func usableName(value jellyfinapi.UserDto) string {
	if name := readableID(value.Name); core.ValidMediaUsername(name) {
		return name
	}
	return ""
}

// mapSessions also returns the reason for each session it skipped.
func mapSessions(values []jellyfinapi.SessionInfoDto) ([]core.PlaybackSession, []skippedSession, error) {
	if len(values) > core.MaxPlaybackSessions {
		return nil, nil, detailedMediaError("list_sessions", core.MediaServerMalformed, "session count exceeds limit", nil)
	}
	sessions := make([]core.PlaybackSession, 0, len(values))
	var skipped []skippedSession
	for _, value := range values {
		if value.NowPlayingItem == nil {
			continue
		}
		session, err := mapSession(value)
		if err != nil {
			skipped = append(skipped, skippedSession{sessionSkipReason(err), knownSession(value)})
			continue
		}
		sessions = append(sessions, session)
	}
	return sessions, skipped, nil
}

// Reasons why a session is skipped. They are metric label values.
const (
	skipMissingIdentity = "missing_identity"
	skipInvalidTime     = "invalid_time"
	skipInvalidStream   = "invalid_stream"
	skipInvalidIdentity = "invalid_identity"
)

type sessionSkipError struct{ reason string }

func (e *sessionSkipError) Error() string { return "session skipped: " + e.reason }

func sessionSkipReason(err error) string {
	if skip, ok := errors.AsType[*sessionSkipError](err); ok {
		return skip.reason
	}
	return "invalid"
}

// skippedSession has what is readable of a session, so that its watch can be found.
type skippedSession struct {
	reason string
	known  core.PlaybackSession
}

func knownSession(value jellyfinapi.SessionInfoDto) core.PlaybackSession {
	return core.PlaybackSession{
		ServerSessionID: readableID(value.Id), DeviceID: readableID(value.DeviceId),
		MediaUserID: uuidString(value.UserId), ItemID: uuidString(value.NowPlayingItem.Id),
	}
}

func (c *Client) reportSkippedSessions(skipped []skippedSession) []core.PlaybackSession {
	known := make([]core.PlaybackSession, 0, len(skipped))
	for _, session := range skipped {
		known = append(known, session.known)
		c.logSkipped("session", session.reason, session.known.MediaUserID, session.known.ItemID)
		if c.observer != nil {
			c.observer.IncPlaybackSessionSkipped(string(core.MediaServerKindJellyfin), session.reason)
		}
	}
	return known
}

func mapSession(value jellyfinapi.SessionInfoDto) (core.PlaybackSession, error) {
	item := value.NowPlayingItem
	if value.UserId == nil || value.DeviceId == nil || *value.DeviceId == "" ||
		item.Id == nil || item.Name == nil || *item.Name == "" || item.Type == nil ||
		value.PlayState == nil || value.LastActivityDate == nil {
		return core.PlaybackSession{}, &sessionSkipError{reason: skipMissingIdentity}
	}
	if readableID(value.DeviceId) == "" || readableID(value.Id) != stringValue(value.Id) {
		return core.PlaybackSession{}, &sessionSkipError{reason: skipInvalidIdentity}
	}
	position, err := positionFromTicks(value.PlayState.PositionTicks)
	if err != nil {
		return core.PlaybackSession{}, &sessionSkipError{reason: skipInvalidTime}
	}
	runtime, err := optionalDurationFromTicks(item.RunTimeTicks)
	if err != nil {
		return core.PlaybackSession{}, &sessionSkipError{reason: skipInvalidTime}
	}
	stream, err := mapStreamDetails(value)
	if err != nil {
		return core.PlaybackSession{}, &sessionSkipError{reason: skipInvalidStream}
	}
	session := core.PlaybackSession{
		ServerSessionID: stringValue(value.Id), MediaUserID: value.UserId.String(),
		Username: stringValue(value.UserName), DeviceID: *value.DeviceId,
		DeviceName: stringValue(value.DeviceName), Client: stringValue(value.Client),
		ItemID: item.Id.String(), ItemName: *item.Name, ItemType: string(*item.Type),
		SeriesID: uuidString(item.SeriesId), SeriesName: stringValue(item.SeriesName), SeasonNumber: cloneInt32(item.ParentIndexNumber),
		EpisodeNumber: cloneInt32(item.IndexNumber), Position: position, Runtime: runtime,
		Paused: boolValue(value.PlayState.IsPaused), PlayMethod: mapPlayMethod(value.PlayState.PlayMethod),
		Stream:         stream,
		LastActivityAt: core.NormalizeTime(*value.LastActivityDate),
	}.WithDisplayText()
	if session.ItemName == "" {
		return core.PlaybackSession{}, &sessionSkipError{reason: skipMissingIdentity}
	}
	return session, nil
}

func mapStreamDetails(value jellyfinapi.SessionInfoDto) (*core.StreamDetails, error) {
	if value.TranscodingInfo != nil {
		return mapTranscodingDetails(*value.TranscodingInfo)
	}
	stream, err := mapDirectStreamDetails(value.NowPlayingItem, value.PlayState)
	if err != nil {
		return nil, err
	}
	if !stream.Valid() {
		return nil, errors.New("session direct stream details are out of range")
	}
	if streamDetailsEmpty(stream) {
		return nil, nil
	}
	return &stream, nil
}

func streamDetailsEmpty(stream core.StreamDetails) bool {
	return stream.Container == "" && stream.VideoCodec == "" && stream.AudioCodec == "" &&
		stream.Bitrate == 0 && stream.Width == 0 && stream.Height == 0 && stream.Framerate == 0 &&
		stream.AudioChannels == 0 && stream.IsVideoDirect == nil && stream.IsAudioDirect == nil &&
		len(stream.TranscodeReasons) == 0
}

func mapTranscodingDetails(info jellyfinapi.TranscodingInfo) (*core.StreamDetails, error) {
	reasons, err := transcodeReasons(info.TranscodeReasons)
	if err != nil {
		return nil, err
	}
	stream := &core.StreamDetails{
		Container: stringValue(info.Container), VideoCodec: stringValue(info.VideoCodec),
		AudioCodec: stringValue(info.AudioCodec), Bitrate: int64Value(info.Bitrate),
		Width: int32Value(info.Width), Height: int32Value(info.Height),
		Framerate: roundedFramerate(info.Framerate), AudioChannels: int32Value(info.AudioChannels),
		IsVideoDirect: cloneBool(info.IsVideoDirect), IsAudioDirect: cloneBool(info.IsAudioDirect),
		TranscodeReasons: reasons,
	}
	if !stream.Valid() {
		return nil, errors.New("session transcoding details are out of range")
	}
	return stream, nil
}

func mapDirectStreamDetails(
	item *jellyfinapi.BaseItemDto,
	playState *jellyfinapi.PlayerStateInfo,
) (core.StreamDetails, error) {
	if item == nil {
		return core.StreamDetails{}, nil
	}
	stream := core.StreamDetails{Container: stringValue(item.Container)}
	if item.MediaStreams == nil {
		return stream, nil
	}
	if len(*item.MediaStreams) > maxSessionMediaStreams {
		return core.StreamDetails{}, errors.New("session media stream count exceeds limit")
	}
	var audioIndex *int32
	if playState != nil {
		audioIndex = playState.AudioStreamIndex
	}
	video, audio := selectDirectStreams(*item.MediaStreams, audioIndex)
	if video != nil {
		stream.VideoCodec = stringValue(video.Codec)
		stream.Bitrate = int64Value(video.BitRate)
		stream.Width = int32Value(video.Width)
		stream.Height = int32Value(video.Height)
		stream.Framerate = roundedFramerate(directVideoFramerate(video))
	}
	if audio != nil {
		stream.AudioCodec = stringValue(audio.Codec)
		stream.AudioChannels = int32Value(audio.Channels)
		if video == nil {
			stream.Bitrate = int64Value(audio.BitRate)
		}
	}
	return stream, nil
}

func selectDirectStreams(
	streams []jellyfinapi.MediaStream,
	audioIndex *int32,
) (*jellyfinapi.MediaStream, *jellyfinapi.MediaStream) {
	var video, selectedAudio, defaultAudio *jellyfinapi.MediaStream
	for index := range streams {
		media := &streams[index]
		if media.Type == nil {
			continue
		}
		switch *media.Type {
		case jellyfinapi.MediaStreamTypeVideo:
			if video == nil {
				video = media
			}
		case jellyfinapi.MediaStreamTypeAudio:
			if defaultAudio == nil && boolValue(media.IsDefault) {
				defaultAudio = media
			}
			if selectedAudio == nil && audioIndex != nil && media.Index != nil && *media.Index == *audioIndex {
				selectedAudio = media
			}
		case jellyfinapi.MediaStreamTypeData, jellyfinapi.MediaStreamTypeEmbeddedImage,
			jellyfinapi.MediaStreamTypeLyric, jellyfinapi.MediaStreamTypeSubtitle:
			continue
		default:
			continue
		}
	}
	if selectedAudio == nil {
		selectedAudio = defaultAudio
	}
	return video, selectedAudio
}

func directVideoFramerate(stream *jellyfinapi.MediaStream) *float32 {
	if stream.ReferenceFrameRate != nil {
		return stream.ReferenceFrameRate
	}
	if stream.AverageFrameRate != nil {
		return stream.AverageFrameRate
	}
	return stream.RealFrameRate
}

func int32Value(value *int32) int32 {
	if value == nil {
		return 0
	}
	return *value
}

func int64Value(value *int32) int64 { return int64(int32Value(value)) }

func roundedFramerate(value *float32) float64 {
	if value == nil {
		return 0
	}
	return math.Round(float64(*value)*100) / 100
}

func transcodeReasons(values *[]jellyfinapi.TranscodeReason) ([]string, error) {
	if values == nil {
		return nil, nil
	}
	if len(*values) > core.MaxStreamTranscodeReasons {
		return nil, errors.New("session transcode reason count exceeds limit")
	}
	reasons := make([]string, 0, len(*values))
	for _, value := range *values {
		reasons = append(reasons, string(value))
	}
	return reasons, nil
}

func positionFromTicks(ticks *int64) (time.Duration, error) {
	if ticks == nil {
		return 0, nil
	}
	if *ticks < 0 || *ticks > math.MaxInt64/100 {
		return 0, errors.New("session position ticks are out of range")
	}
	return time.Duration(*ticks) * 100 * time.Nanosecond, nil
}

func optionalDurationFromTicks(ticks *int64) (*time.Duration, error) {
	if ticks == nil {
		return nil, nil
	}
	value, err := positionFromTicks(ticks)
	if err != nil {
		return nil, errors.New("session runtime ticks are out of range")
	}
	return &value, nil
}

func mapPlayMethod(value *jellyfinapi.PlayMethod) core.PlayMethod {
	if value == nil {
		return core.PlayMethodUnknown
	}
	switch string(*value) {
	case "DirectPlay":
		return core.PlayMethodDirectPlay
	case "DirectStream":
		return core.PlayMethodDirectStream
	case "Transcode":
		return core.PlayMethodTranscode
	default:
		return core.PlayMethodUnknown
	}
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func boolValue(value *bool) bool { return value != nil && *value }

func cloneInt32(value *int32) *int32 {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func (c *Client) getJSON(ctx context.Context, operation, path string, target any) (time.Time, error) {
	body, started, err := c.getWithRetry(ctx, operation, path)
	if err != nil {
		return time.Time{}, err
	}
	if bytes.Count(body, []byte(",")) > maxResponseValues {
		c.observe(operation, "malformed", started)
		return time.Time{}, detailedMediaError(operation, core.MediaServerMalformed, "response has too many values", nil)
	}
	// Invalid UTF-8 becomes U+FFFD here.
	if err := json.Unmarshal(body, target); err != nil {
		c.observe(operation, "malformed", started)
		return time.Time{}, detailedMediaError(operation, core.MediaServerMalformed, "response is not the expected JSON", err)
	}
	return started, nil
}

func (c *Client) observe(operation, outcome string, started time.Time) {
	if c.observer != nil {
		c.observer.ObserveMediaServerRequest(
			string(core.MediaServerKindJellyfin), operation, outcome, time.Since(started).Seconds(),
		)
	}
}
