// Package sabnzbd calls SABnzbd 4.2.0 and later. Each call is a POST with the key in its
// body, so the key is in no address and in no log that keeps addresses.
package sabnzbd

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	maxAnswerBytes = 10 << 20
	callTimeout    = time.Minute // An upload can be 32 MiB.
	// defaultCategory is the name that SABnzbd has for no category.
	defaultCategory = "*"
)

// oldest is the first version that leaves the files of a failed job alone when only the
// job goes. Versions before it delete the whole folder, whatever the call asks for.
var oldest = [3]int{4, 2, 0}

const oldVersionDetail = "before 4.2.0, SABnzbd deletes the whole folder of a failed job when Bloom removes only the job"

// Config is one SABnzbd.
type Config struct {
	// Address is the program, with or without the final /api.
	Address string
	APIKey  core.SecretText
	// Gate starts each call. Nil lets each of them out.
	Gate core.ModuleGate
	// Resolver and Dialer replace the network in tests.
	Resolver outbound.Resolver
	Dialer   outbound.Dialer
}

// Client makes one attempt for each call. The caller decides when to try again.
type Client struct {
	endpoint string
	apiKey   core.SecretText
	guard    *outbound.Client
}

var (
	_ core.DownloadClientReader   = (*Client)(nil)
	_ core.DownloadClientWriter   = (*Client)(nil)
	_ core.DownloadRemovalPlanner = (*Client)(nil)
)

// New checks the configuration. It makes no call.
func New(config Config) (*Client, error) {
	guard, err := outbound.New(outbound.Policy{
		Address: config.Address, Secrets: []core.SecretText{config.APIKey}, Timeout: callTimeout,
		Gate: config.Gate, Resolver: config.Resolver, Dialer: config.Dialer,
	})
	if err != nil {
		return nil, fmt.Errorf("sabnzbd address: %w", err)
	}
	endpoint := strings.TrimRight(config.Address, "/")
	if !strings.HasSuffix(endpoint, "/api") {
		endpoint += "/api"
	}
	return &Client{endpoint: endpoint, apiKey: config.APIKey, guard: guard}, nil
}

// HoldsSecret reports whether a text has the credential in it.
func (c *Client) HoldsSecret(text string) bool { return c.guard.HoldsSecret(text) }

// Test asks for the version first, without the key: what answers wrongly never gets it.
func (c *Client) Test(ctx context.Context, category string) (core.DownloadClientInfo, error) {
	const operation = "test"
	version, err := c.version(ctx, operation)
	info := core.DownloadClientInfo{Version: version}
	if err != nil {
		return info, err
	}
	categories, err := c.categories(ctx, operation)
	if err != nil {
		return info, c.whichKey(ctx, err)
	}
	info.Categories = categories
	if !slices.Contains(categories, known(category)) {
		return info, failure(operation, core.DownloadClientUnknownCategory)
	}
	return info, nil
}

// version returns the version, and an error when it is older than Bloom needs.
func (c *Client) version(ctx context.Context, operation string) (string, error) {
	var answer struct{ Version string }
	if err := c.ask(ctx, operation, parameters{"mode": "version"}, &answer); err != nil {
		return "", err
	}
	version, supported := downloader.ReadVersion(answer.Version, oldest)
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

// whichKey tells the NZB key from a wrong one. SABnzbd refuses both with the same words,
// but the NZB key may add: an upload without a file is refused for the missing file then,
// and adds nothing.
func (c *Client) whichKey(ctx context.Context, err error) error {
	failed, ok := errors.AsType[*core.DownloadClientError](err)
	if !ok || failed.Reason != core.DownloadClientWrongKey {
		return err
	}
	if downloader.ReasonOf(c.ask(ctx, failed.Operation, c.withKey(parameters{"mode": "addfile"}), nil)) == core.DownloadClientRejected {
		return failure(failed.Operation, core.DownloadClientAddOnlyKey)
	}
	return err
}

func (c *Client) categories(ctx context.Context, operation string) ([]string, error) {
	var answer struct{ Categories []string }
	if err := c.ask(ctx, operation, c.withKey(parameters{"mode": "get_cats"}), &answer); err != nil {
		return nil, err
	}
	if len(answer.Categories) == 0 {
		return nil, failure(operation, core.DownloadClientMalformed)
	}
	return answer.Categories, nil
}

// known is the name of a category at SABnzbd, which has small letters only.
func known(category string) string { return cmp.Or(strings.ToLower(category), defaultCategory) }

type parameters map[string]string

func (c *Client) withKey(values parameters) parameters {
	values["apikey"] = c.apiKey.Reveal()
	return values
}

// ask makes a call that adds nothing, and reads its answer into target, if there is one.
func (c *Client) ask(ctx context.Context, operation string, values parameters, target any) error {
	return downloader.WithDelivery(c.call(ctx, operation, values, nil, target), "")
}

// call says with the Delivery of its error whether SABnzbd can have acted on it.
func (c *Client) call(ctx context.Context, operation string, values parameters, file []byte, target any) error {
	body, contentType, err := form(values, file)
	if err != nil {
		return failure(operation, core.DownloadClientMalformed)
	}
	response, err := c.guard.Post(ctx, outbound.Post{URL: c.endpoint, ContentType: contentType, Body: body, MaxBytes: maxAnswerBytes})
	if err != nil {
		return downloader.CallFailure(core.DownloadClientSABnzbd, operation, err)
	}
	if failed := readAnswer(operation, response); failed != nil {
		return failed
	}
	if target != nil && json.Unmarshal(response.Body, target) != nil {
		unclear := failure(operation, core.DownloadClientMalformed)
		unclear.Delivery = core.DownloadUncertain
		return unclear
	}
	return nil
}

// readAnswer returns nothing for a good answer. Only the refusals that SABnzbd itself has
// say that it did not take a job. A gateway before it can answer with any status and its
// own JSON, while SABnzbd has the job, so everything else is uncertain.
func readAnswer(operation string, response outbound.Response) *core.DownloadClientError {
	if reason := refusal(response.Status, response.Body); reason != "" {
		failed := failure(operation, reason)
		failed.Delivery = core.DownloadUncertain
		if reason == core.DownloadClientWrongKey || reason == core.DownloadClientHostRefused {
			failed.Delivery = core.DownloadRefused
		}
		return failed
	}
	var outcome struct {
		Error  string
		Status json.RawMessage // A yes or no, and in "fullstatus" everything about SABnzbd.
		IDs    *[]string       `json:"nzo_ids"` // SABnzbd sends an empty list with a file that it refuses.
	}
	failed := failure(operation, core.DownloadClientMalformed)
	failed.Delivery = core.DownloadUncertain
	switch err := json.Unmarshal(response.Body, &outcome); {
	case err == nil && string(outcome.Status) == "false":
		failed.Reason = core.DownloadClientRejected
		if outcome.Error == "" && outcome.IDs != nil && len(*outcome.IDs) == 0 {
			failed.Delivery = core.DownloadRefused
		}
		return failed
	case err != nil || outcome.Error != "":
		return failed
	default:
		return nil
	}
}

// form writes the parameters in a fixed order, and the file as SABnzbd wants it. The name
// of the file must end in .nzb; the job gets its name from a parameter. Each file has a name of
// its own: with a folder for backups, SABnzbd takes a name that it had before for a duplicate.
func form(values parameters, file []byte) (body []byte, contentType string, err error) {
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	values["output"] = "json"
	for _, name := range slices.Sorted(maps.Keys(values)) {
		err = errors.Join(err, writer.WriteField(name, values[name]))
	}
	if file != nil {
		part, partErr := writer.CreateFormFile("name", string(core.FindDownloadMark(values["nzbname"]))+".nzb")
		if partErr != nil {
			return nil, "", partErr
		}
		_, writeErr := part.Write(file)
		err = errors.Join(err, writeErr)
	}
	err = errors.Join(err, writer.Close()) // It writes the last line, so the body is complete only now.
	return buffer.Bytes(), writer.FormDataContentType(), err
}

// refusal reads the plain texts with which SABnzbd refuses a call. It returns "" for an
// answer of the API.
func refusal(status int, body []byte) core.DownloadClientReason {
	text := string(body[:min(len(body), 200)])
	switch {
	case status == http.StatusOK:
		return ""
	case status == http.StatusForbidden && strings.Contains(text, "API Key"):
		return core.DownloadClientWrongKey
	case status == http.StatusForbidden && strings.Contains(text, "Hostname verification"):
		return core.DownloadClientHostRefused
	case status == http.StatusForbidden || status == http.StatusUnauthorized:
		return core.DownloadClientAccessDenied
	case status >= http.StatusInternalServerError:
		return core.DownloadClientUnavailable
	default:
		return core.DownloadClientMalformed
	}
}

func failure(operation string, reason core.DownloadClientReason) *core.DownloadClientError {
	return downloader.Failure(core.DownloadClientSABnzbd, operation, reason)
}
