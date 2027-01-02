// Package qbittorrent calls qBittorrent 5.0.0 and later.
package qbittorrent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	maxAnswerBytes = 20 << 20
	callTimeout    = time.Minute
	formType       = "application/x-www-form-urlencoded"
)

// oldest is the first version with the words and calls for a stopped torrent that Bloom
// uses. Before it, they were the ones for a paused one.
var oldest = [3]int{5, 0, 0}

const (
	oldVersionDetail = "before 5.0.0, qBittorrent has other words for the states of a torrent"
	oldForKeysDetail = "only qBittorrent 5.2.0 and later have API keys"
)

// Config is one qBittorrent. It has a key, or a user and a password.
type Config struct {
	Address  string
	APIKey   core.SecretText
	Username string
	Password core.SecretText
	// Login makes each sign-in, when it is set. So several processes can take turns, and
	// it can refuse one. Its error is the one of the call then.
	Login func(ctx context.Context, attempt func(context.Context) error) error
	// Gate starts each call. Nil lets each of them out.
	Gate core.ModuleGate
	// Resolver and Dialer replace the network in tests.
	Resolver outbound.Resolver
	Dialer   outbound.Dialer
}

// Client makes one attempt for each call. Only a call that a session ended before is made
// again, after a new sign-in.
type Client struct {
	endpoint string
	config   Config
	guard    *outbound.Client

	mu      sync.Mutex
	session http.Header
	// wrong is true after a refused login. qBittorrent bans an address for an hour after five
	// of them, so this client never tries a wrong login again. Another one has new settings.
	wrong bool

	pause sync.Mutex
	// paused is what the session said at pauseRead.
	paused    bool
	pauseRead time.Time

	// lookWait is the time between two looks whether files are gone.
	lookWait time.Duration
}

var (
	_ core.DownloadClientReader = (*Client)(nil)
	_ core.DownloadFileLister   = (*Client)(nil)
	_ core.DownloadFileDeleter  = (*Client)(nil)
)

// New checks the configuration. It makes no call.
func New(config Config) (*Client, error) {
	guard, err := outbound.New(outbound.Policy{
		Address: config.Address, Secrets: []core.SecretText{config.APIKey, config.Password}, Timeout: callTimeout,
		Gate: config.Gate, Resolver: config.Resolver, Dialer: config.Dialer,
	})
	if err != nil {
		return nil, fmt.Errorf("qbittorrent address: %w", err)
	}
	if config.Login == nil {
		config.Login = func(ctx context.Context, attempt func(context.Context) error) error { return attempt(ctx) }
	}
	client := &Client{endpoint: strings.TrimRight(config.Address, "/") + "/api/v2/", config: config, guard: guard, lookWait: time.Second}
	if config.APIKey != (core.SecretText{}) {
		client.session = http.Header{"Authorization": {"Bearer " + config.APIKey.Reveal()}}
	}
	return client, nil
}

// HoldsSecret reports whether a text has the credential in it.
func (c *Client) HoldsSecret(text string) bool { return c.guard.HoldsSecret(text) }

// Test signs in and checks the version and the category.
func (c *Client) Test(ctx context.Context, category string) (core.DownloadClientInfo, error) {
	const operation = "test"
	version, err := c.version(ctx, operation)
	info := core.DownloadClientInfo{Version: version}
	if err != nil {
		return info, err
	}
	settings, err := c.settings(ctx, operation)
	if err != nil {
		return info, err
	}
	info.Categories = slices.Sorted(maps.Keys(settings.categories))
	if settings.MergeTrackers {
		info.Refuses = core.DownloadClientMergesTrackers
	}
	if _, known := settings.categories[category]; !known && category != "" {
		return info, failure(operation, core.DownloadClientUnknownCategory)
	}
	return info, nil
}

// version returns also an old one, together with its error.
func (c *Client) version(ctx context.Context, operation string) (string, error) {
	answer, err := c.get(ctx, operation, "app/version", nil)
	if err != nil {
		return "", err
	}
	version, supported := downloader.ReadVersion(string(answer), oldest)
	if version == "" {
		return "", failure(operation, core.DownloadClientMalformed)
	}
	if !supported {
		old := failure(operation, core.DownloadClientOldVersion)
		old.Detail = oldVersionDetail
		return version, old
	}
	return version, nil
}

// settings are the ones that an addition depends on.
type settings struct {
	MergeTrackers bool   `json:"merge_trackers"`
	Folder        string `json:"save_path"`
	PartEnabled   bool   `json:"temp_path_enabled"`
	Part          string `json:"temp_path"` // For unfinished torrents.
	// categories has the folder of each category. It can be empty or relative.
	categories map[string]struct{ SavePath string }
}

func (c *Client) settings(ctx context.Context, operation string) (settings, error) {
	var found settings
	if err := c.read(ctx, operation, "app/preferences", nil, &found); err != nil {
		return settings{}, err
	}
	if found.Folder == "" {
		return settings{}, failure(operation, core.DownloadClientMalformed)
	}
	return found, c.read(ctx, operation, "torrents/categories", nil, &found.categories)
}

// read gets JSON.
func (c *Client) read(ctx context.Context, operation, path string, query url.Values, target any) error {
	answer, err := c.get(ctx, operation, path, query)
	if err != nil {
		return err
	}
	if json.Unmarshal(answer, target) != nil || bytes.Equal(bytes.TrimSpace(answer), []byte("null")) {
		return failure(operation, core.DownloadClientMalformed)
	}
	return nil
}

func (c *Client) get(ctx context.Context, operation, path string, query url.Values) ([]byte, error) {
	address := c.endpoint + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	response, err := c.signedIn(ctx, operation, func(session http.Header) (outbound.Response, error) {
		return c.guard.Get(ctx, outbound.Request{URL: address, Header: session, MaxBytes: maxAnswerBytes})
	})
	return response.Body, downloader.WithDelivery(err, "")
}

// signedIn makes a call with the session, or with a new one when qBittorrent has ended it, or
// wants a login now from an address that it let in before.
// It refused the first call then and did nothing, so the second one is the only one.
func (c *Client) signedIn(ctx context.Context, operation string, call func(http.Header) (outbound.Response, error)) (outbound.Response, error) {
	for first := true; ; first = false {
		session, err := c.signIn(ctx, operation)
		if err != nil {
			return outbound.Response{}, downloader.WithDelivery(err, core.DownloadNotSent)
		}
		response, err := call(session)
		if err != nil {
			return outbound.Response{}, downloader.CallFailure(core.DownloadClientQBittorrent, operation, err)
		}
		failed := c.refusal(operation, response)
		if failed == nil {
			return response, nil
		}
		if !first || !needsLogin(failed) {
			return response, failed
		}
		c.forget(session)
	}
}

func (c *Client) forget(session http.Header) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session.Get("Cookie") == session.Get("Cookie") {
		c.session = nil
	}
}

// signIn returns the headers of the session. It asks for the version first, without a
// login: qBittorrent says with 401 that it does not accept the host name of the address.
// Later it says the same for a wrong password. And nothing else gets the password.
func (c *Client) signIn(ctx context.Context, operation string) (http.Header, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wrong {
		return nil, failure(operation, core.DownloadClientWrongLogin)
	}
	if c.session != nil {
		return c.session, nil
	}
	response, err := c.guard.Get(ctx, outbound.Request{URL: c.endpoint + "app/version", MaxBytes: maxAnswerBytes})
	if err != nil {
		return nil, downloader.CallFailure(core.DownloadClientQBittorrent, operation, err)
	}
	failed := c.refusal(operation, response)
	if failed == nil {
		c.session = http.Header{} // It lets this address in without a login.
		return c.session, nil
	}
	if !needsLogin(failed) {
		return nil, failed
	}
	err = c.config.Login(ctx, func(ctx context.Context) error {
		var loginErr error
		c.session, loginErr = c.login(ctx, operation)
		return loginErr
	})
	c.wrong = downloader.ReasonOf(err) == core.DownloadClientWrongLogin
	return c.session, err
}

// login answers a wrong password with "Fails." before 5.2, and with 401 since then.
func (c *Client) login(ctx context.Context, operation string) (http.Header, error) {
	form := url.Values{"username": {c.config.Username}, "password": {c.config.Password.Reveal()}}
	response, err := c.guard.Post(ctx, outbound.Post{URL: c.endpoint + "auth/login", ContentType: formType, Body: []byte(form.Encode()), MaxBytes: maxAnswerBytes})
	if err != nil {
		return nil, downloader.CallFailure(core.DownloadClientQBittorrent, operation, err)
	}
	if response.Status == http.StatusUnauthorized || string(response.Body) == "Fails." {
		return nil, failure(operation, core.DownloadClientWrongLogin)
	}
	if failed := c.refusal(operation, response); failed != nil {
		return nil, failed
	}
	for _, line := range response.Header.Values("Set-Cookie") {
		if cookie, err := http.ParseSetCookie(line); err == nil && strings.Contains(cookie.Name, "SID") {
			return http.Header{"Cookie": {cookie.Name + "=" + cookie.Value}}, nil
		}
	}
	return nil, failure(operation, core.DownloadClientMalformed)
}

// refusal returns nothing for a good answer. Only the words of qBittorrent itself say that
// it refused the call and did nothing. A gateway before it can answer with the same status
// while qBittorrent has the torrent, so that is uncertain.
func (c *Client) refusal(operation string, response outbound.Response) *core.DownloadClientError {
	failed := failure(operation, core.DownloadClientMalformed)
	failed.Delivery = core.DownloadRefused
	body := string(bytes.TrimSpace(response.Body))
	switch status := response.Status; {
	case status >= http.StatusOK && status < http.StatusMultipleChoices:
		return nil
	case status == http.StatusForbidden && strings.HasPrefix(body, "Your IP address has been banned"):
		failed.Reason = core.DownloadClientBanned
	case status == http.StatusForbidden && body == "Forbidden" && c.config.APIKey != (core.SecretText{}):
		failed.Reason, failed.Detail = core.DownloadClientWrongKey, oldForKeysDetail
	case status == http.StatusForbidden && body == "Forbidden":
		failed.Reason = core.DownloadClientAccessDenied // There is no session.
	case status == http.StatusUnauthorized && body == "Unauthorized":
		failed.Reason = core.DownloadClientHostRefused
	case status == http.StatusConflict && body == "Conflict", status == http.StatusUnsupportedMediaType && strings.HasPrefix(body, "Error: '"):
		failed.Reason = core.DownloadClientRejected
	default:
		failed.Reason, failed.Delivery = foreignReason(status), core.DownloadUncertain
	}
	return failed
}

// foreignReason is for an answer that qBittorrent itself does not have.
func foreignReason(status int) core.DownloadClientReason {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return core.DownloadClientAccessDenied
	case status >= http.StatusInternalServerError:
		return core.DownloadClientUnavailable
	default:
		return core.DownloadClientMalformed
	}
}

// needsLogin is true only for the words of qBittorrent itself. A gateway with a sign-in of
// its own gets neither the password nor a second call.
func needsLogin(failed *core.DownloadClientError) bool {
	return failed.Reason == core.DownloadClientAccessDenied && failed.Delivery == core.DownloadRefused
}

func failure(operation string, reason core.DownloadClientReason) *core.DownloadClientError {
	return downloader.Failure(core.DownloadClientQBittorrent, operation, reason)
}
