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
		// lookup answers the list of people. Nil means a list without the name.
		lookup func() (*http.Response, error)
	}{
		"timeout, lookup fails":      {answer: fails(context.DeadlineExceeded), lookup: status(http.StatusInternalServerError), unsettled: true},
		"server error, lookup fails": {answer: status(http.StatusInternalServerError), lookup: fails(io.ErrUnexpectedEOF), unsettled: true},
		"timeout":                    {answer: fails(context.DeadlineExceeded), unsettled: true},
		"lost response":              {answer: fails(io.ErrUnexpectedEOF), unsettled: true},
		"gateway timeout":            {answer: status(http.StatusGatewayTimeout), unsettled: true},
		"bad gateway":                {answer: status(http.StatusBadGateway), unsettled: true},
		"refused connection":         {answer: fails(&net.OpError{Op: "dial", Err: errors.New("refused")}), unsettled: false},
		"overloaded":                 {answer: status(http.StatusServiceUnavailable), unsettled: false},
		"server error":               {answer: status(http.StatusInternalServerError), unsettled: false},
		"refused name":               {answer: status(http.StatusBadRequest), unsettled: false},
		"refused credentials":        {answer: status(http.StatusUnauthorized), unsettled: false},
	} {
		t.Run(name, func(t *testing.T) {
			client := newTransportClient(t, roundTripFunc(func(request *http.Request) (*http.Response, error) {
				if request.Method == http.MethodPost {
					return testCase.answer()
				}
				if testCase.lookup != nil {
					return testCase.lookup()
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
