//go:build runtime

package runtime_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

const helperPath = "/indexers/helper"

type helperState struct {
	Helper  *struct{ ID, Address string }
	Version string
}

func (s *site) helperNow(ctx context.Context, t *testing.T) helperState {
	t.Helper()
	var state helperState
	s.do(ctx, t, http.StatusOK, "helper-now", http.MethodGet, helperPath, nil, &state)
	return state
}

// helperSaved saves a helper on the running version, which must have Indexers on.
func (s *site) helperSaved(ctx context.Context, t *testing.T, address string) helperState {
	t.Helper()
	var state helperState
	s.do(ctx, t, http.StatusOK, "helper-saved", http.MethodPut, helperPath, object{"address": address}, &state)
	return state
}

// checkHelper: SD-9 for the address of the helper, and SD-11 for it. No site uses it yet.
func checkHelper(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	before := len(s.helper.Calls("", ""))
	if state := s.helperNow(ctx, t); before != 0 || state.Helper != nil {
		t.Errorf("before anybody saved one: %+v, and %d calls", state, before)
	}
	s.refuseHelpers(ctx, t)
	if state := s.helperNow(ctx, t); state.Helper != nil || len(s.helper.Calls("", "/target")) != 0 {
		t.Errorf("after the refusals: %+v, and %d calls at the target of the redirect", state, len(s.helper.Calls("", "/target")))
	}
	saved := s.helperSaved(ctx, t, s.helper.URL)
	if saved.Helper == nil || saved.Helper.Address != s.helper.URL || saved.Version != standin.HelperVersion {
		t.Fatalf("the right address gave %+v", saved)
	}
	s.memberLeavesHelper(ctx, t, saved.Helper.ID)
	s.waitForHelper(ctx, t, "it works", "ok")
	if err := s.helper.TakeDown(); err != nil {
		t.Fatal(err)
	}
	s.waitForHelper(ctx, t, "it is away", "failed unreachable")
	if status, refused := s.answer(ctx, t, s.api, http.MethodPut, helperPath, object{"address": s.helper.URL}); status != http.StatusUnprocessableEntity || refused.Reason != "unreachable" {
		t.Errorf("a save while it is away: %d %+v", status, refused)
	}
	if err := s.helper.Resume(); err != nil {
		t.Fatal(err)
	}
	s.waitForHelper(ctx, t, "it is back", "ok")
	s.do(ctx, t, http.StatusNoContent, "helper-removed", http.MethodDelete, helperPath, nil, nil)
	if state := s.helperNow(ctx, t); state.Helper != nil {
		t.Errorf("after the removal: %+v", state)
	}
	s.waitForHelper(ctx, t, "it is no connection any more", "")
	for _, call := range s.helper.Calls("", "/v1") {
		if call.Method != http.MethodPost || call.Body != `{"cmd":"sessions.list"}` {
			t.Errorf("the helper got %s %s", call.Method, call.Body)
		}
	}
}

// refuseHelpers: each wrong address has its own reason, and nothing is saved.
func (s *site) refuseHelpers(ctx context.Context, t *testing.T) {
	t.Helper()
	server, err := url.Parse(s.helper.URL)
	if err != nil {
		t.Fatal(err)
	}
	own, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer closeIt(t, own.Close)
	reached := make(chan struct{}, 1)
	go func() {
		if connection, acceptErr := own.Accept(); acceptErr == nil {
			reached <- struct{}{}
			closeIt(t, connection.Close)
		}
	}()
	_, port, err := net.SplitHostPort(own.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	for address, want := range map[string]string{
		s.helper.URL + "/page":          `"reason":"not_a_helper"`,
		s.helper.URL + "/other":         `"reason":"not_a_helper"`,
		s.helper.URL + "/nothing":       `"reason":"not_a_helper"`,
		s.helper.URL + "/moved":         `"reason":"not_a_helper"`,
		s.helper.URL + "/broken":        `"reason":"helper_failed"`,
		"http://127.0.0.1:" + port:      `"code":"forbidden_address"`,
		"http://localhost:" + port:      `"code":"forbidden_address"`,
		"http://169.254.169.254:8191":   `"code":"forbidden_address"`,
		"http://me:word@" + server.Host: `"code":"invalid"`,
	} {
		status, body, sendErr := s.api.Send(ctx, http.MethodPut, helperPath, object{"address": address})
		if sendErr != nil || status != http.StatusUnprocessableEntity || !strings.Contains(string(body), want) {
			t.Errorf("%s: %d %s (%v), want 422 with %s", address, status, body, sendErr, want)
		}
	}
	select {
	case <-reached:
		t.Error("a helper on this machine got a connection")
	default:
	}
}

// memberLeavesHelper: the access matrix has every other person.
func (s *site) memberLeavesHelper(ctx context.Context, t *testing.T, id string) {
	t.Helper()
	calls := len(s.helper.Calls("", "/other"))
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		if status, refused := s.answer(ctx, t, s.member, method, helperPath, object{"address": s.helper.URL + "/other"}); status != http.StatusForbidden {
			t.Errorf("%s as a member: %d %+v", method, status, refused)
		}
	}
	if state := s.helperNow(ctx, t); state.Helper == nil || state.Helper.ID != id || len(s.helper.Calls("", "/other")) != calls {
		t.Errorf("after the calls of a member: %+v", state)
	}
}

func (s *site) waitForHelper(ctx context.Context, t *testing.T, name, want string) {
	t.Helper()
	s.wait(ctx, t, 2*time.Minute, "the helper: "+name, func(ctx context.Context) error {
		var answer struct {
			Items []struct{ Kind, Status, Failure string }
		}
		if err := s.api.Expect(ctx, http.StatusOK, "helper-connection", http.MethodGet, "/connections", nil, &answer); err != nil {
			return err
		}
		got := ""
		for _, one := range answer.Items {
			if one.Kind == "indexer_helper" {
				got = strings.TrimSpace(one.Status + " " + one.Failure)
			}
		}
		if got != want {
			return fmt.Errorf("the connection is %q, want %q", got, want)
		}
		return nil
	})
}

// leaveHelpedSite is a site that may use the helper, and has a pass.
func (s *site) leaveHelpedSite(ctx context.Context, t *testing.T, name string) {
	t.Helper()
	s.indexer.BotCheck(standin.CheckedPath, true)
	body := s.newDefinedSite(ctx, t, "pagetable", name, standin.CheckedPath)
	body["use_helper"] = true
	s.do(ctx, t, http.StatusCreated, "helped-site", http.MethodPost, "/indexers/sites", body, nil)
}

const oldHelpedSite = "Old helped site"

// keepsPasses tells whether the running version stores what it got from the helper. No route
// shows it, so the table does.
func (s *site) keepsPasses(ctx context.Context, t *testing.T) bool {
	t.Helper()
	_, exists := s.snapshot(ctx, t)[unsavedPasses]
	return exists
}

// fillPass lets the helper pass the bot check of the site once more. The call of each route has
// removed the helper, and every pass with it.
func (s *site) fillPass(ctx context.Context, t *testing.T) {
	t.Helper()
	if s.keepsPasses(ctx, t) {
		s.do(ctx, t, http.StatusOK, "old-pass", http.MethodPost, "/indexers/sites/"+s.indexerNamed(ctx, t, oldHelpedSite).ID+"/test", nil, nil)
	}
}

// checkHelperAfterReturn: SD-12 for the helper. The older version kept it and made no call.
func checkHelperAfterReturn(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	before := records.Snapshot{"indexer_helper": state.before["indexer_helper"]}
	if changed := records.Compare(before, s.snapshot(ctx, t)); len(before["indexer_helper"].Rows) != 1 || len(changed) != 0 {
		encoded, err := json.Marshal(before["indexer_helper"].Rows)
		t.Errorf("stored before were %s (%v), and these changed: %v", encoded, err, changed)
	}
	if !olderHas(t, helperPath) {
		for _, call := range s.helper.Calls("", "") {
			if call.At.After(state.backAt) && call.At.Before(state.forwardAt) {
				t.Errorf("the older version called the helper at %s", call.At)
			}
		}
	}
	id := text(find(state.before["indexer_sites"], "name", "Helped site")["id"])
	was, is := find(state.before["indexer_site_definitions"], "site_id", id), find(s.snapshot(ctx, t)["indexer_site_definitions"], "site_id", id)
	if find(state.before[unsavedPasses], "site_id", id) == nil || was == nil || is["use_helper"] != was["use_helper"] || was["use_helper"] == "0" || was["use_helper"] == "FALSE" {
		t.Errorf("the site used the helper: %v, and now: %v, and %d passes were stored", was["use_helper"], is["use_helper"], len(state.before[unsavedPasses].Rows))
	}
	s.do(ctx, t, http.StatusOK, "helped-after-return", http.MethodPost, "/indexers/sites/"+id+"/test", nil, nil)
	s.waitForHelper(ctx, t, "it works after the second upgrade", "ok")
}
