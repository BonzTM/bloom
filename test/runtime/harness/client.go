package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Client uses the API as the page in a browser does, and keeps the last answer
// to each name as evidence.
type Client struct {
	base, evidence string
	http           *http.Client
	header, value  string
}

// Visitor returns a client without a session.
func (b *Bloom) Visitor() *Client {
	return &Client{base: b.URL + "/api/v1", evidence: b.evidence, http: &http.Client{Timeout: 30 * time.Second}}
}

// Metrics returns what Bloom counts for a monitoring system.
func (b *Bloom) Metrics(ctx context.Context) ([]byte, error) {
	client := b.Visitor()
	client.base = b.URL
	return client.Download(ctx, "/metrics")
}

// Holder returns a client that sends one header with each request, such as the
// Cookie of a session. It follows no redirect and keeps no cookie, so each of its
// requests is the same. Without a name it is a visitor.
func (b *Bloom) Holder(name, value string) *Client {
	client := b.Visitor()
	client.header, client.value = name, value
	client.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

// SignIn returns a client with a new session of an account.
func (b *Bloom) SignIn(ctx context.Context, username, password string) (*Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("make a cookie jar: %w", err)
	}
	client := b.Visitor()
	client.http.Jar = jar
	credentials := map[string]string{"username": username, "password": password}
	return client, client.Expect(ctx, http.StatusOK, "sign-in-"+username, http.MethodPost, "/auth/login", credentials, nil)
}

// SignInElsewhere signs in through the identity provider, as a browser does: it
// follows each redirect, and ends at a page of Bloom.
func (b *Bloom) SignInElsewhere(ctx context.Context) (*Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("make a cookie jar: %w", err)
	}
	client := b.Visitor()
	client.http.Jar = jar
	status, answer, err := client.send(ctx, http.MethodPost, "/auth/oidc/start", "application/x-www-form-urlencoded", http.NoBody)
	if err == nil && status != http.StatusOK {
		err = fmt.Errorf("the sign-in ended with %d: %s", status, answer)
	}
	return client, err
}

// FinishElsewhere signs in through the identity provider with the header of this
// client, and returns the answer to the last step, the callback. A session of this
// client goes along as a cookie, because Bloom replaces it in the first step.
func (c *Client) FinishElsewhere(ctx context.Context) (int, []byte, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return 0, nil, fmt.Errorf("make a cookie jar: %w", err)
	}
	address, err := url.Parse(c.base)
	if err != nil {
		return 0, nil, err
	}
	browser := *c
	if c.header == "Cookie" {
		cookies, cookieErr := http.ParseCookie(c.value)
		if cookieErr != nil {
			return 0, nil, cookieErr
		}
		for _, cookie := range cookies {
			cookie.Path = "/" // As Bloom set it, so that its next one replaces this one.
		}
		jar.SetCookies(address, cookies)
		browser.header = ""
	}
	browser.http = &http.Client{Timeout: c.http.Timeout, Jar: jar, CheckRedirect: func(_ *http.Request, via []*http.Request) error {
		if strings.HasSuffix(via[len(via)-1].URL.Path, "/auth/oidc/callback") {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	return browser.send(ctx, http.MethodPost, "/auth/oidc/start", "application/x-www-form-urlencoded", http.NoBody)
}

// Cookie returns the session of this client as a header.
func (c *Client) Cookie() string {
	address, err := url.Parse(c.base)
	if err != nil || c.http.Jar == nil {
		return ""
	}
	pairs := make([]string, 0, 1)
	for _, cookie := range c.http.Jar.Cookies(address) {
		pairs = append(pairs, cookie.Name+"="+cookie.Value)
	}
	return strings.Join(pairs, "; ")
}

// Upload sends fields and one file as a browser sends a form.
func (c *Client) Upload(ctx context.Context, name, path string, fields map[string]string, file []byte) error {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	var err error
	for field, value := range fields {
		err = errors.Join(err, form.WriteField(field, value))
	}
	part, partErr := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="export.zip"`}, "Content-Type": {"application/zip"},
	})
	if err = errors.Join(err, partErr); err == nil {
		_, err = part.Write(file)
	}
	if err = errors.Join(err, form.Close()); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	status, answer, err := c.send(ctx, http.MethodPost, path, form.FormDataContentType(), &body)
	if err == nil && status != http.StatusCreated {
		err = fmt.Errorf("answered %d: %s", status, answer)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// Send sends one request and returns the status and up to one megabyte of the answer.
func (c *Client) Send(ctx context.Context, method, path string, input any) (int, []byte, error) {
	var body io.Reader = http.NoBody
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return 0, nil, fmt.Errorf("encode the request: %w", err)
		}
		body = bytes.NewReader(encoded)
	}
	return c.send(ctx, method, path, "application/json", body)
}

// SendText sends a body as it is written, for a JSON body or a form.
func (c *Client) SendText(ctx context.Context, method, path, contentType, body string) (int, []byte, error) {
	return c.send(ctx, method, path, contentType, strings.NewReader(body))
}

func (c *Client) send(ctx context.Context, method, path, contentType string, body io.Reader) (int, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return 0, nil, fmt.Errorf("make the request: %w", err)
	}
	request.Header.Set("Content-Type", contentType)
	if c.header != "" {
		request.Header.Set(c.header, c.value)
	}
	response, err := c.http.Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("send the request: %w", err)
	}
	answer, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	_ = response.Body.Close()
	if err != nil {
		return 0, nil, fmt.Errorf("read the answer: %w", err)
	}
	return response.StatusCode, answer, nil
}

// Download returns a complete answer of any size. Another status than 200 is an error.
func (c *Client) Download(ctx context.Context, path string) (_ []byte, err error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	if c.header != "" {
		request.Header.Set(c.header, c.value)
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, response.Body.Close()) }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %d", path, response.StatusCode)
	}
	return io.ReadAll(response.Body)
}

// Expect sends one request and decodes the answer into output. Another status is an error.
func (c *Client) Expect(ctx context.Context, status int, name, method, path string, input, output any) error {
	got, answer, err := c.Send(ctx, method, path, input)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if err := os.WriteFile(filepath.Join(c.evidence, name+".json"), answer, 0o600); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if got != status {
		return fmt.Errorf("%s: %s %s answered %d, want %d: %s", name, method, path, got, status, answer)
	}
	if output == nil {
		return nil
	}
	if err := json.Unmarshal(answer, output); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// Patient returns the same client for an answer that takes as long as Bloom lets a check take.
func (c *Client) Patient() *Client {
	patient := *c
	patient.http = &http.Client{Timeout: 45 * time.Second, Jar: c.http.Jar, CheckRedirect: c.http.CheckRedirect}
	return &patient
}
