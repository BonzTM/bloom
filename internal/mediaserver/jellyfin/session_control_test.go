package jellyfin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

const controllableSession = `[{"Id":"session/1","UserId":"11111111-1111-4111-8111-111111111111",` +
	`"SupportsMediaControl":%t,"SupportedCommands":[%s],` +
	`"NowPlayingItem":{"Id":"%s"}}]`

const (
	controlUser = "11111111-1111-4111-8111-111111111111"
	controlItem = "22222222-2222-4222-8222-222222222222"
	otherItem   = "33333333-3333-4333-8333-333333333333"
)

type sentCommand struct{ path, body string }

type sessionServer struct {
	mu       sync.Mutex
	sessions string
	status   int
	sent     []sentCommand
}

func (s *sessionServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		_, _ = fmt.Fprint(w, s.sessions)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.sent = append(s.sent, sentCommand{path: r.URL.EscapedPath(), body: string(body)})
	s.mu.Unlock()
	w.WriteHeader(s.status)
}

func controlTarget() core.PlaybackSessionTarget {
	return core.PlaybackSessionTarget{SessionID: "session/1", MediaUserID: controlUser, ItemID: controlItem}
}

func TestStopSession(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, sessions string
		status         int
		want           error
		sent           int
	}{
		{"stops the live item", fmt.Sprintf(controllableSession, true, "", controlItem), http.StatusNoContent, nil, 1},
		{"session gone", `[]`, http.StatusNoContent, core.ErrPlaybackSessionEnded, 0},
		{"moved to another item", fmt.Sprintf(controllableSession, true, "", otherItem), http.StatusNoContent, core.ErrPlaybackSessionEnded, 0},
		{"not controllable", fmt.Sprintf(controllableSession, false, "", controlItem), http.StatusNoContent, core.ErrPlaybackSessionNotControllable, 0},
		{"ends between the read and the command", fmt.Sprintf(controllableSession, true, "", controlItem), http.StatusNotFound, core.ErrPlaybackSessionEnded, 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			upstream := &sessionServer{sessions: test.sessions, status: test.status}
			server := httptest.NewServer(upstream)
			defer server.Close()
			err := newTestClient(t, server, nil).StopSession(t.Context(), controlTarget())
			if !errors.Is(err, test.want) {
				t.Fatalf("StopSession = %v, want %v", err, test.want)
			}
			if len(upstream.sent) != test.sent {
				t.Fatalf("commands = %+v, want %d", upstream.sent, test.sent)
			}
			if test.sent == 1 && upstream.sent[0].path != "/Sessions/session%2F1/Playing/Stop" {
				t.Fatalf("path = %q", upstream.sent[0].path)
			}
		})
	}
}

func TestStopSessionIsNotRetried(t *testing.T) {
	t.Parallel()
	upstream := &sessionServer{
		sessions: fmt.Sprintf(controllableSession, true, "", controlItem), status: http.StatusServiceUnavailable,
	}
	server := httptest.NewServer(upstream)
	defer server.Close()
	err := newTestClient(t, server, nil).StopSession(t.Context(), controlTarget())
	var mediaErr *core.MediaServerError
	if !errors.As(err, &mediaErr) || len(upstream.sent) != 1 {
		t.Fatalf("StopSession = %v after %d commands, want one failed attempt", err, len(upstream.sent))
	}
}

func TestMessageSession(t *testing.T) {
	t.Parallel()
	upstream := &sessionServer{
		sessions: fmt.Sprintf(controllableSession, true, `"DisplayMessage"`, otherItem), status: http.StatusNoContent,
	}
	server := httptest.NewServer(upstream)
	defer server.Close()
	client := newTestClient(t, server, nil)
	// The next episode does not matter to a message: it is the same person.
	if err := client.MessageSession(t.Context(), controlTarget(), `Back at "nine"`); err != nil {
		t.Fatalf("MessageSession: %v", err)
	}
	var sent map[string]any
	if len(upstream.sent) != 1 || json.Unmarshal([]byte(upstream.sent[0].body), &sent) != nil ||
		sent["Text"] != `Back at "nine"` || len(sent) != 1 {
		t.Fatalf("sent = %+v", upstream.sent)
	}
	for _, text := range []string{"", " padded", "two\nlines"} {
		if err := client.MessageSession(t.Context(), controlTarget(), text); !errors.Is(err, core.ErrInvalidArgument) {
			t.Fatalf("MessageSession(%q) = %v, want ErrInvalidArgument", text, err)
		}
	}
	upstream.sessions = fmt.Sprintf(controllableSession, true, "", controlItem)
	if err := client.MessageSession(t.Context(), controlTarget(), "hi"); !errors.Is(err, core.ErrPlaybackSessionNotControllable) {
		t.Fatalf("MessageSession without DisplayMessage = %v", err)
	}
}
