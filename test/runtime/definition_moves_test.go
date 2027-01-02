//go:build runtime

package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

// checkMovedSite is SD-8 and SD-11 for an approval. A newer definition names another scheme, and
// the one after it another port. The key stands in the address of each call, and is encoded there.
func checkMovedSite(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	const oldLink = "https://tracker.invalid/"
	withKey := []string{`inputs: {name: "{{ .Keywords }}"`, `inputs: {key: "{{ .Config.apikey }}", name: "{{ .Keywords }}"`}
	publish := func(link string) {
		t.Helper()
		archive, err := standin.PackTrackerVersion(append([]string{oldLink, link}, withKey...)...)
		s.uploadSet(ctx, t, archive, err)
	}
	publish(s.indexer.URL + trackerPath + "/")
	site := s.addTracker(ctx, t, "Moved tracker")

	secure, connections := countConnections(ctx, t)
	publish("https://" + secure + trackerPath + "/")
	s.approveMove(ctx, t, site, "https://"+secure+trackerPath+"/", func() int { return int(connections.Load()) }, refusal{"indexer_check_failed", "unavailable", ""})
	if connections.Load() == 0 {
		t.Error("the control failed: with the login, Bloom did not call the address with https")
	}

	next, err := standin.NewIndexer(ctx, *address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := next.Close(); err != nil {
			t.Error(err)
		}
	}()
	publish(next.URL + trackerPath + "/")
	began := time.Now()
	s.approveMove(ctx, t, site, next.URL+trackerPath+"/", func() int { return len(next.Calls("", "")) }, refusal{})
	calls := next.Calls("", trackerPath+"/api/torrents")
	if len(calls) != 1 || !standin.HasIndexerKey(calls[0].Query) {
		t.Errorf("after the approval the new address got %d searches, want one with the key", len(calls))
	}
	moved := s.storedTracker(ctx, t, site.ID)
	if !strings.HasPrefix(moved.Address, next.URL) || moved.Definition.Update != nil || moved.Failure != nil || moved.Revision != site.Revision+1 {
		t.Errorf("after the approval the site is %+v with %+v", moved, moved.Definition.Update)
	}
	old := len(s.trackerCalls(began))
	s.do(ctx, t, http.StatusOK, "moved-tracker-after", http.MethodPost, "/indexers/sites/"+site.ID+"/test", nil, nil)
	if got := len(s.trackerCalls(began)); got != old || len(next.Calls("", trackerPath)) <= len(calls) {
		t.Errorf("a test after the approval makes %d calls at the old address", got-old)
	}
	s.do(ctx, t, http.StatusNoContent, "moved-tracker-removed", http.MethodDelete, "/indexers/sites/"+site.ID, nil, nil)
}

// approveMove waits until the site stands as moved, and saves the form of the newer definition:
// as a member, without the login, and with it. The new address gets nothing before the last one.
func (s *site) approveMove(ctx context.Context, t *testing.T, site definedSite, link string, calls func() int, want refusal) {
	t.Helper()
	s.wait(ctx, t, minutePass, "the site has moved to "+link, func(context.Context) error {
		got := s.storedTracker(ctx, t, site.ID).Definition.Update
		if got == nil || got.State != "moved" || got.Address != link {
			return fmt.Errorf("it is %+v", got)
		}
		var form struct{ Addresses []string }
		s.do(ctx, t, http.StatusOK, "moved-tracker-form", http.MethodGet, "/indexers/sites/"+site.ID+"/form?version=newer", nil, &form)
		if !slices.Equal(form.Addresses, []string{link}) {
			return fmt.Errorf("the form names %q", form.Addresses)
		}
		return nil
	})
	s.do(ctx, t, http.StatusOK, "moved-tracker-before", http.MethodPost, "/indexers/sites/"+site.ID+"/test", nil, nil)
	var form struct {
		DefinitionChecksum string `json:"definition_checksum"`
	}
	path := "/indexers/sites/" + site.ID
	s.do(ctx, t, http.StatusOK, "moved-tracker-form", http.MethodGet, path+"/form?version=newer", nil, &form)
	change := object{"name": site.Name, "address": link, "revision": site.Revision, "definition_checksum": form.DefinitionChecksum}
	if status, refused := s.answer(ctx, t, s.api, http.MethodPut, path, change); status != http.StatusUnprocessableEntity || refused.Code != "validation_failed" {
		t.Errorf("without the login the approval gets %d %+v", status, refused)
	}
	change["settings"] = object{"apikey": standin.IndexerKey}
	if status, refused := s.answer(ctx, t, s.member, http.MethodPut, path, change); status != http.StatusForbidden {
		t.Errorf("the approval of a member gets %d %+v", status, refused)
	}
	if got := calls(); got != 0 {
		t.Errorf("before the approval %s got %d calls", link, got)
	}
	if got := s.storedTracker(ctx, t, site.ID); got.Address != site.Address || got.Revision != site.Revision || got.Failure != nil {
		t.Errorf("before the approval the site is %+v", got)
	}
	status, refused := s.answer(ctx, t, s.api, http.MethodPut, path, change)
	if (status == http.StatusOK) != (want == refusal{}) || refused != want {
		t.Errorf("with the login the approval gets %d %+v, want %+v", status, refused, want)
	}
}

// storedTracker is the site as the list shows it.
func (s *site) storedTracker(ctx context.Context, t *testing.T, id string) definedSite {
	t.Helper()
	var page struct{ Items []definedSite }
	s.do(ctx, t, http.StatusOK, "stored-tracker", http.MethodGet, "/indexers/sites", nil, &page)
	index := slices.IndexFunc(page.Items, func(one definedSite) bool { return one.ID == id })
	if index < 0 {
		t.Fatal("the site is gone")
	}
	return page.Items[index]
}

// countConnections listens on an address that ends each connection. It counts also those that
// never become a call, such as the start of TLS.
func countConnections(ctx context.Context, t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", net.JoinHostPort(*address, "0"))
	if err != nil {
		t.Fatal(err)
	}
	var count atomic.Int64
	done := make(chan error, 1)
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				done <- err
				return
			}
			count.Add(1)
			if err := connection.Close(); err != nil {
				done <- err
				return
			}
		}
	}()
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
		if err := <-done; !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	})
	return listener.Addr().String(), &count
}
