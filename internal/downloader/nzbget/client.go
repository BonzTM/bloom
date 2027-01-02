// Package nzbget calls NZBGet 16 and later.
package nzbget

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	// maxAnswerBytes is for the history, which NZBGet gives as a whole. A job takes about 2 KB.
	maxAnswerBytes = 64 << 20
	callTimeout    = time.Minute
)

// oldest is the first version that keeps a job for a broken file. Before it, such a file left
// nothing behind, and its answer was the same as for a full disk.
var oldest = [3]int{16, 0, 0}

const oldVersionDetail = "before 16, NZBGet forgets a broken NZB file without a word"

// Config is one NZBGet, with its main user or its restricted one.
type Config struct {
	Address  string
	Username string
	Password core.SecretText
	// Gate starts each call. Nil lets each of them out.
	Gate core.ModuleGate
	// Resolver and Dialer replace the network in tests.
	Resolver outbound.Resolver
	Dialer   outbound.Dialer
}

// Client makes one attempt for each call.
type Client struct {
	endpoint string
	login    core.SecretText
	guard    *outbound.Client
	// pauseWait is short in tests.
	pauseWait time.Duration
}

var (
	_ core.DownloadClientReader   = (*Client)(nil)
	_ core.DownloadClientWriter   = (*Client)(nil)
	_ core.DownloadPauser         = (*Client)(nil)
	_ core.DownloadRemovalPlanner = (*Client)(nil)
)

// New checks the configuration. It makes no call.
func New(config Config) (*Client, error) {
	if strings.Contains(config.Username, ":") { // The password would begin there.
		return nil, fmt.Errorf("nzbget user: %w", core.ErrInvalidArgument)
	}
	login := core.NewSecretText(base64.StdEncoding.EncodeToString([]byte(config.Username + ":" + config.Password.Reveal())))
	guard, err := outbound.New(outbound.Policy{
		Address: config.Address, Secrets: []core.SecretText{config.Password, login}, Timeout: callTimeout,
		Gate: config.Gate, Resolver: config.Resolver, Dialer: config.Dialer,
	})
	if err != nil {
		return nil, fmt.Errorf("nzbget address: %w", err)
	}
	return &Client{endpoint: strings.TrimRight(config.Address, "/") + "/jsonrpc", login: login, guard: guard, pauseWait: time.Second}, nil
}

// HoldsSecret reports whether a text has the credential in it.
func (c *Client) HoldsSecret(text string) bool { return c.guard.HoldsSecret(text) }

// Test checks the login, the version, the rights, and the category.
func (c *Client) Test(ctx context.Context, category string) (core.DownloadClientInfo, error) {
	const operation = "test"
	var answer string
	if err := c.call(ctx, operation, "version", nil, &answer); err != nil {
		return core.DownloadClientInfo{}, downloader.WithDelivery(err, "")
	}
	version, supported := downloader.ReadVersion(answer, oldest)
	if version == "" {
		return core.DownloadClientInfo{}, failure(operation, core.DownloadClientMalformed)
	}
	info := core.DownloadClientInfo{Version: version}
	if !supported {
		old := failure(operation, core.DownloadClientOldVersion)
		old.Detail = oldVersionDetail
		return info, old
	}
	categories, err := c.categories(ctx, operation)
	if err != nil {
		return info, downloader.WithDelivery(err, "")
	}
	info.Categories = categories
	if category != "" && !slices.Contains(categories, category) {
		return info, unknownCategory(operation, category)
	}
	return info, nil
}

// unknownCategory also says when NZBGet has no way to name the category: it turns each
// character above U+FFFF, such as an emoji, into a dot.
func unknownCategory(operation, category string) *core.DownloadClientError {
	failed := failure(operation, core.DownloadClientUnknownCategory)
	if strings.ContainsFunc(category, func(character rune) bool { return character > 0xFFFF }) {
		failed.Detail = "NZBGet cannot pass on an emoji, so the category needs another name there"
	}
	return failed
}

var categoryName = regexp.MustCompile(`(?i)^Category\d+\.Name$`)

// categories reads the settings. For the main user, they have each password of NZBGet, so
// nothing but the names leaves this function.
func (c *Client) categories(ctx context.Context, operation string) ([]string, error) {
	var settings []struct{ Name, Value string }
	if err := c.call(ctx, operation, "config", nil, &settings); err != nil {
		return nil, err
	}
	var found []string
	for _, one := range settings {
		if categoryName.MatchString(one.Name) && one.Value != "" {
			found = append(found, one.Value)
		}
	}
	return found, nil
}

// call makes one call. Its error says with Delivery whether NZBGet can have acted on it.
func (c *Client) call(ctx context.Context, operation, method string, arguments []any, target any) error {
	body, err := encode(method, arguments)
	if err != nil {
		return fmt.Errorf("nzbget %s: %w", operation, err)
	}
	response, err := c.guard.Post(ctx, outbound.Post{
		URL: c.endpoint, Header: http.Header{"Authorization": {"Basic " + c.login.Reveal()}},
		ContentType: "application/json", Body: body, MaxBytes: maxAnswerBytes,
	})
	if err != nil {
		return downloader.CallFailure(core.DownloadClientNZBGet, operation, err)
	}
	result, failed := readAnswer(operation, response)
	if failed != nil {
		return failed
	}
	if bytes.Equal(result, []byte("null")) || json.Unmarshal(result, target) != nil {
		return downloader.WithDelivery(failure(operation, core.DownloadClientMalformed), core.DownloadUncertain)
	}
	return nil
}

// encode writes each character as it is. NZBGet reads an escape such as \u65e5 wrongly, and
// can lose the rest of a name with it, and so the mark.
func encode(method string, arguments []any) ([]byte, error) {
	if arguments == nil {
		arguments = []any{}
	}
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(struct {
		Method string `json:"method"`
		Params []any  `json:"params"`
	}{method, arguments})
	return body.Bytes(), err
}

// readAnswer returns the result. Only the words of NZBGet itself say that it refused a call
// and did nothing. A gateway before it can answer with any status while NZBGet has the job,
// so everything else is uncertain.
func readAnswer(operation string, response outbound.Response) (json.RawMessage, *core.DownloadClientError) {
	failed := failure(operation, core.DownloadClientMalformed)
	failed.Delivery = core.DownloadUncertain
	switch status := response.Status; {
	case status == http.StatusUnauthorized && isNZBGet(response.Header):
		failed.Reason, failed.Delivery = core.DownloadClientWrongLogin, core.DownloadRefused
		return nil, failed
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		failed.Reason = core.DownloadClientAccessDenied
		return nil, failed
	case status >= http.StatusInternalServerError:
		failed.Reason = core.DownloadClientUnavailable
		return nil, failed
	case status != http.StatusOK:
		return nil, failed
	}
	var answer struct {
		Result json.RawMessage
		Error  struct {
			Name string
			Code int
		}
	}
	err := json.Unmarshal(response.Body, &answer)
	switch {
	case err == nil && answer.Error.Name == "JSONRPCError":
		failed.Reason, failed.Delivery = core.DownloadClientRejected, core.DownloadRefused
		if answer.Error.Code == http.StatusUnauthorized { // The user that can only add.
			failed.Reason = core.DownloadClientAddOnlyKey
		}
		return nil, failed
	case err != nil || answer.Result == nil:
		return nil, failed
	}
	return answer.Result, nil
}

// isNZBGet tells its own refusal from the one of a gateway with a login of its own. A gateway
// often replaces the first header, and NZBGet leaves out the second one for some settings.
func isNZBGet(header http.Header) bool {
	return strings.HasPrefix(header.Get("Server"), "nzbget-") || strings.Contains(header.Get("WWW-Authenticate"), `"NZBGet"`)
}

func failure(operation string, reason core.DownloadClientReason) *core.DownloadClientError {
	return downloader.Failure(core.DownloadClientNZBGet, operation, reason)
}

var errNoNumber = errors.New("no number of a job")
