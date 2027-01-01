package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"time"
)

// Client uses the API as the page in a browser does, and keeps the last answer
// to each name as evidence.
type Client struct {
	base, evidence string
	http           *http.Client
}

// SignIn returns a client with a new session of an account.
func (b *Bloom) SignIn(ctx context.Context, username, password string) (*Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("make a cookie jar: %w", err)
	}
	client := &Client{base: b.URL + "/api/v1", evidence: b.evidence, http: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
	credentials := map[string]string{"username": username, "password": password}
	return client, client.Expect(ctx, http.StatusOK, "sign-in-"+username, http.MethodPost, "/auth/login", credentials, nil)
}

// Expect sends one request and decodes the answer into output. Another status is an error.
func (c *Client) Expect(ctx context.Context, status int, name, method, path string, input, output any) error {
	body, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if input == nil {
		request.Body = http.NoBody
		request.ContentLength = 0
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	answer, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	_ = response.Body.Close()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if err := os.WriteFile(filepath.Join(c.evidence, name+".json"), answer, 0o600); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if response.StatusCode != status {
		return fmt.Errorf("%s: %s %s answered %d, want %d: %s", name, method, path, response.StatusCode, status, answer)
	}
	if output == nil {
		return nil
	}
	if err := json.Unmarshal(answer, output); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
