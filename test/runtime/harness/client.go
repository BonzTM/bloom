package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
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
}

// Visitor returns a client without a session.
func (b *Bloom) Visitor() *Client {
	return &Client{base: b.URL + "/api/v1", evidence: b.evidence, http: &http.Client{Timeout: 30 * time.Second}}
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
	request, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return 0, nil, fmt.Errorf("make the request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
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
