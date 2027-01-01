package jellyfin

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// A create without an answer may still make the user later. An answer from the
// media server, or a request that never left, settles it.
func TestCreateUserTellsWhetherTheCreateMayStillRun(t *testing.T) {
	status := func(code int) func() (*http.Response, error) {
		return func() (*http.Response, error) {
			return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	}
	fails := func(err error) func() (*http.Response, error) {
		return func() (*http.Response, error) { return nil, err }
	}
	for name, testCase := range map[string]struct {
		answer    func() (*http.Response, error)
		unsettled bool
	}{
		"timeout":             {fails(context.DeadlineExceeded), true},
		"lost response":       {fails(io.ErrUnexpectedEOF), true},
		"gateway timeout":     {status(http.StatusGatewayTimeout), true},
		"bad gateway":         {status(http.StatusBadGateway), true},
		"refused connection":  {fails(&net.OpError{Op: "dial", Err: errors.New("refused")}), false},
		"overloaded":          {status(http.StatusServiceUnavailable), false},
		"server error":        {status(http.StatusInternalServerError), false},
		"refused name":        {status(http.StatusBadRequest), false},
		"refused credentials": {status(http.StatusUnauthorized), false},
	} {
		t.Run(name, func(t *testing.T) {
			client := newTransportClient(t, roundTripFunc(func(request *http.Request) (*http.Response, error) {
				if request.Method == http.MethodPost {
					return testCase.answer()
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("[]"))}, nil
			}))
			user, err := client.CreateUser(t.Context(), "new-user", "Th1s-is-a-unique-password!")
			if err == nil || user != (core.MediaUser{}) || errors.Is(err, core.ErrMediaUserCreateUnsettled) != testCase.unsettled {
				t.Fatalf("CreateUser = %+v, %v; want unsettled %t", user, err, testCase.unsettled)
			}
		})
	}
}
