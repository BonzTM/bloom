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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	maxAnswerBytes = 10 << 20
	callTimeout    = time.Minute // An upload can be 100 MB.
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
	_ core.DownloadClientReader = (*Client)(nil)
	_ core.DownloadClientWriter = (*Client)(nil)
)

// New checks the configuration. It makes no call.
func New(config Config) (*Client, error) {
	guard, err := outbound.New(outbound.Policy{
		Address: config.Address, Secrets: []core.SecretText{config.APIKey}, Timeout: callTimeout,
		Resolver: config.Resolver, Dialer: config.Dialer,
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

// Test asks for the version first, without the key: what answers wrongly never gets it.
func (c *Client) Test(ctx context.Context, category string) (core.DownloadClientInfo, error) {
	const operation = "test"
	var answer struct{ Version string }
	if err := c.ask(ctx, operation, parameters{"mode": "version"}, &answer); err != nil {
		return core.DownloadClientInfo{}, err
	}
	version, supported := readVersion(answer.Version)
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
		return info, c.whichKey(ctx, err)
	}
	info.Categories = categories
	if !slices.Contains(categories, known(category)) {
		return info, failure(operation, core.DownloadClientUnknownCategory)
	}
	return info, nil
}

// whichKey tells the NZB key from a wrong one. SABnzbd refuses both with the same words,
// but the NZB key may add: an upload without a file is refused for the missing file then,
// and adds nothing.
func (c *Client) whichKey(ctx context.Context, err error) error {
	failed, ok := errors.AsType[*core.DownloadClientError](err)
	if !ok || failed.Reason != core.DownloadClientWrongKey {
		return err
	}
	rejected, ok := errors.AsType[*core.DownloadClientError](c.ask(ctx, failed.Operation, c.withKey(parameters{"mode": "addfile"}), nil))
	if ok && rejected.Reason == core.DownloadClientRejected {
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

var versionNumber = regexp.MustCompile(`^(\d{1,4})\.(\d{1,4})\.(\d{1,4})(.{0,20})$`)

// readVersion returns the three numbers, and whether Bloom supports them. A test version
// of the oldest one comes before it.
func readVersion(text string) (version string, supported bool) {
	parts := versionNumber.FindStringSubmatch(text)
	if parts == nil {
		return "", false
	}
	var numbers [3]int
	for index := range numbers {
		number, err := strconv.Atoi(parts[index+1])
		if err != nil {
			return "", false
		}
		numbers[index] = number
	}
	order := slices.Compare(numbers[:], oldest[:])
	return strings.Join(parts[1:4], "."), order > 0 || order == 0 && parts[4] == ""
}

type parameters map[string]string

func (c *Client) withKey(values parameters) parameters {
	values["apikey"] = c.apiKey.Reveal()
	return values
}

// ask makes a call that adds nothing, and reads its answer into target, if there is one.
func (c *Client) ask(ctx context.Context, operation string, values parameters, target any) error {
	err := c.call(ctx, operation, values, nil, target)
	if failed, ok := errors.AsType[*core.DownloadClientError](err); ok {
		failed.Delivery = ""
	}
	return err
}

// call says with the Delivery of its error whether SABnzbd can have acted on it.
func (c *Client) call(ctx context.Context, operation string, values parameters, file []byte, target any) error {
	body, contentType, err := form(values, file)
	if err != nil {
		return failure(operation, core.DownloadClientMalformed)
	}
	response, err := c.guard.Post(ctx, outbound.Post{URL: c.endpoint, ContentType: contentType, Body: body, MaxBytes: maxAnswerBytes})
	if err != nil {
		return guardFailure(operation, err)
	}
	if reason := refusal(response.Status, response.Body); reason != "" {
		return delivered(failure(operation, reason), response.Status)
	}
	var outcome struct {
		Error  string
		Status *bool
	}
	if json.Unmarshal(response.Body, &outcome) != nil {
		return delivered(failure(operation, core.DownloadClientMalformed), response.Status)
	}
	if outcome.Error != "" || outcome.Status != nil && !*outcome.Status {
		rejected := failure(operation, core.DownloadClientRejected)
		rejected.Delivery = core.DownloadRefused
		return rejected
	}
	if target != nil && json.Unmarshal(response.Body, target) != nil {
		return delivered(failure(operation, core.DownloadClientMalformed), response.Status)
	}
	return nil
}

// form writes the parameters in a fixed order, and the file as SABnzbd wants it. The name
// of the file must end in .nzb; the job gets its name from a parameter.
func form(values parameters, file []byte) (body []byte, contentType string, err error) {
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	values["output"] = "json"
	for _, name := range slices.Sorted(maps.Keys(values)) {
		err = errors.Join(err, writer.WriteField(name, values[name]))
	}
	if file != nil {
		part, partErr := writer.CreateFormFile("name", "release.nzb")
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
	return &core.DownloadClientError{Kind: core.DownloadClientSABnzbd, Operation: operation, Reason: reason}
}

// delivered says whether an answered call can have added a job: a refused one cannot.
func delivered(failed *core.DownloadClientError, status int) *core.DownloadClientError {
	failed.Delivery = core.DownloadUncertain
	if status >= http.StatusBadRequest && status < http.StatusInternalServerError {
		failed.Delivery = core.DownloadRefused
	}
	return failed
}

func guardFailure(operation string, err error) error {
	failed := failure(operation, core.DownloadClientUnreachable)
	failed.Delivery, failed.Err = core.DownloadNotSent, err
	refused, ok := errors.AsType[*outbound.Error](err)
	if !ok {
		return failed
	}
	failed.Detail = string(refused.Reason)
	if refused.Arrived {
		failed.Delivery = core.DownloadUncertain
	}
	switch refused.Reason {
	case outbound.FailedTimeout:
		failed.Reason = core.DownloadClientTimeout
	case outbound.FailedCanceled, outbound.FailedCertificate, outbound.FailedUnreachable:
	case outbound.FailedTooLarge, outbound.RefusedRedirects:
		failed.Reason = core.DownloadClientMalformed
	default: // Every other reason is a refused address or body.
		failed.Reason = core.DownloadClientBlocked
	}
	return failed
}
