//go:build runtime

package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

const clientsPath = "/downloaders/clients"

// downloadClientChecks run one after the other on the same installation (spec 0005).
var downloadClientChecks = []struct {
	name string
	run  func(context.Context, *testing.T, *site)
}{
	{"clients-off", checkClientsOff},
	{"clients-save", checkClientSave},
	{"clients-change", checkClientChange},
	{"clients-health", checkClientHealth},
	{"clients-no-calls-while-off", checkNoClientCallsWhileOff},
	{"clients-secrets", checkClientSecrets},
}

func TestDownloadClients(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	ctx := expect(t, len(downloadClientChecks)*len(strings.Split(*engines, ",")), 12*time.Minute+*moduleOff)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newSite(ctx, t, engine, engine+"-clients", *binary)
			for _, check := range downloadClientChecks {
				t.Run(check.name, func(t *testing.T) {
					t.Cleanup(func() { record(t, s.evidence) })
					check.run(ctx, t, s)
				})
			}
		})
	}
}

type downloadClient struct {
	ID            string
	Name          string
	HasCredential bool `json:"has_credential"`
	LoginRefused  bool `json:"login_refused"`
	Revision      int
}

func (s *site) newClient(name, kind, user, credential string) object {
	return object{"name": name, "kind": kind, "address": s.downloadClients.URL + "/" + kind, "username": user, "credential": credential, "category": standin.ClientCategory}
}

// addClient saves the SABnzbd of the stand-in. The module must be on.
func (s *site) addClient(ctx context.Context, t *testing.T, name string) downloadClient {
	t.Helper()
	var saved downloadClient
	s.do(ctx, t, http.StatusCreated, "client-"+name, http.MethodPost, clientsPath, s.newClient(name, "sabnzbd", "", standin.ClientKey), &saved)
	return saved
}

// clientChecked waits until the running version has checked each client once, which takes
// up to a minute.
func (s *site) clientChecked(ctx context.Context, t *testing.T) {
	t.Helper()
	s.wait(ctx, t, minutePass, "the download client was checked", func(ctx context.Context) error {
		var states struct{ Items []connection }
		err := s.api.Expect(ctx, http.StatusOK, "client-checked", http.MethodGet, "/connections", nil, &states)
		for _, state := range states.Items {
			if state.Kind == "download_client" && state.Status != "ok" {
				err = errors.Join(err, fmt.Errorf("%s is %s", state.Name, state.Status))
			}
		}
		return err
	})
}

// checkClientsOff: IX-1 as DL-1 asks, on a new installation.
func checkClientsOff(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	some := clientsPath + "/" + noRecord
	body := s.newClient("Client", "sabnzbd", "", standin.ClientKey)
	s.switchModule(ctx, t, "indexers", true) // The other module changes nothing here.
	for _, call := range [][2]string{{http.MethodGet, clientsPath}, {http.MethodPost, clientsPath}, {http.MethodPost, clientsPath + "/check"}, {http.MethodPut, some}, {http.MethodDelete, some}, {http.MethodPost, some + "/test"}} {
		if status, refused := s.answer(ctx, t, s.api, call[0], call[1], body); status != http.StatusNotFound || refused.Code != "module_disabled" {
			t.Errorf("%s %s as the owner: %d %+v, want 404 module_disabled", call[0], call[1], status, refused)
		}
		if status, refused := s.answer(ctx, t, s.member, call[0], call[1], body); status != http.StatusNotFound || refused.Code != "module_disabled" {
			t.Errorf("%s %s as a member: %d %+v, want 404 module_disabled", call[0], call[1], status, refused)
		}
		if status, _ := s.answer(ctx, t, s.bloom.Visitor(), call[0], call[1], body); status != http.StatusUnauthorized {
			t.Errorf("%s %s as a visitor: %d, want 401", call[0], call[1], status)
		}
	}
	if calls := len(s.downloadClients.Calls("", "")); calls != 0 {
		t.Errorf("the clients got %d calls", calls)
	}
}

// checkClientSave: DL-3 for each kind. Only the right data is saved.
func checkClientSave(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.switchModule(ctx, t, "downloaders", true)
	var check struct {
		Version    string
		Categories []string
	}
	first := s.newClient("", "sabnzbd", "", standin.ClientKey)
	first["name"], first["category"] = "Not saved", ""
	s.do(ctx, t, http.StatusOK, "client-check", http.MethodPost, clientsPath+"/check", first, &check)
	if check.Version != "5.2.1" || !slices.Equal(check.Categories, []string{"*", standin.ClientCategory}) {
		t.Errorf("the check says %+v", check)
	}
	s.addClient(ctx, t, "Right SABnzbd")
	s.do(ctx, t, http.StatusCreated, "client-nzbget", http.MethodPost, clientsPath, s.newClient("Right NZBGet", "nzbget", standin.ClientUser, standin.ClientPassword), nil)
	s.do(ctx, t, http.StatusCreated, "client-qbittorrent", http.MethodPost, clientsPath, s.newClient("Right qBittorrent", "qbittorrent", standin.ClientUser, standin.ClientPassword), nil)
	old := s.newClient("Old", "sabnzbd", "", standin.ClientKey)
	old["address"] = s.downloadClients.URL + "/old"
	category := func(one object) object { one["category"] = "films"; return one }
	for name, test := range map[string]struct {
		input  object
		reason string
	}{
		"a wrong key":                      {s.newClient("Key", "sabnzbd", "", "not-the-key"), "wrong_key"},
		"the NZB key":                      {s.newClient("NZB", "sabnzbd", "", standin.ClientNZBKey), "add_only_key"},
		"an old version":                   {old, "old_version"},
		"an unknown category":              {category(s.newClient("Category", "sabnzbd", "", standin.ClientKey)), "unknown_category"},
		"a wrong password for NZBGet":      {s.newClient("Password", "nzbget", standin.ClientUser, "not-the-password"), "wrong_login"},
		"an unknown category of NZBGet":    {category(s.newClient("Category", "nzbget", standin.ClientUser, standin.ClientPassword)), "unknown_category"},
		"a wrong password for qBittorrent": {s.newClient("Password", "qbittorrent", standin.ClientUser, "not-the-password"), "wrong_login"},
		"a wrong key for qBittorrent":      {s.newClient("Key", "qbittorrent", "", "not-the-key"), "wrong_key"},
		"another program at the address":   {s.newClient("Page", "qbittorrent", standin.ClientUser, standin.ClientPassword), "malformed"},
		"an unknown category, qBittorrent": {category(s.newClient("Category", "qbittorrent", standin.ClientUser, standin.ClientPassword)), "unknown_category"},
	} {
		if name == "another program at the address" {
			test.input["address"] = s.downloadClients.URL + "/nothing"
		}
		if status, refused := s.answer(ctx, t, s.api, http.MethodPost, clientsPath, test.input); status != http.StatusUnprocessableEntity || refused.Code != "download_client_check_failed" || refused.Reason != test.reason {
			t.Errorf("%s: %d %+v, want 422 %s", name, status, refused, test.reason)
		}
	}
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, clientsPath, s.newClient("RIGHT sabNZBD", "sabnzbd", "", standin.ClientKey)); status != http.StatusConflict || refused.Code != "already_exists" {
		t.Errorf("the same name: %d %+v", status, refused)
	}
	names := make([]string, 0, 3)
	for _, one := range s.listClients(ctx, t) {
		names = append(names, one.Name)
	}
	if !slices.Equal(names, []string{"Right NZBGet", "Right qBittorrent", "Right SABnzbd"}) {
		t.Errorf("saved are %q, want only the three that work", names)
	}
}

func (s *site) listClients(ctx context.Context, t *testing.T) []downloadClient {
	t.Helper()
	var list struct{ Items []downloadClient }
	s.do(ctx, t, http.StatusOK, "client-list", http.MethodGet, clientsPath, nil, &list)
	return list.Items
}

func (s *site) clientNamed(ctx context.Context, t *testing.T, name string) downloadClient {
	t.Helper()
	for _, one := range s.listClients(ctx, t) {
		if one.Name == name {
			return one
		}
	}
	t.Fatalf("no client %q", name)
	return downloadClient{}
}

// checkClientChange: IX-3 for clients, two people at once, and a form without the key.
func checkClientChange(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	path := clientsPath + "/" + s.clientNamed(ctx, t, "Right SABnzbd").ID
	change := s.newClient("SABnzbd again", "sabnzbd", "", "")
	change["revision"] = 1
	before := s.snapshot(ctx, t)["download_clients"]
	for _, call := range [][2]string{{http.MethodPost, clientsPath}, {http.MethodPost, clientsPath + "/check"}, {http.MethodPut, path}, {http.MethodPost, path + "/test"}, {http.MethodDelete, path}} {
		if status, refused := s.answer(ctx, t, s.member, call[0], call[1], change); status != http.StatusForbidden {
			t.Errorf("%s %s as a member: %d %+v, want 403", call[0], call[1], status, refused)
		}
	}
	if after := s.snapshot(ctx, t)["download_clients"]; fmt.Sprint(after.Rows) != fmt.Sprint(before.Rows) {
		t.Errorf("a member changed the clients: %v", after.Rows)
	}
	var changed downloadClient
	s.do(ctx, t, http.StatusOK, "client-change", http.MethodPut, path, change, &changed)
	if status, refused := s.answer(ctx, t, s.api, http.MethodPut, path, change); changed.Revision != 2 || !changed.HasCredential || status != http.StatusConflict || refused.Code != "download_client_changed" {
		t.Errorf("the change gave %+v, and a second one from the old page %d %+v", changed, status, refused)
	}
	s.do(ctx, t, http.StatusOK, "client-test", http.MethodPost, path+"/test", nil, nil)
	change["revision"], change["address"] = 2, strings.Replace(s.downloadClients.URL, "http://", "https://", 1)+"/sabnzbd"
	s.checkStoredCredential(ctx, t, strings.TrimPrefix(path, clientsPath+"/"), change["address"])
	calls := len(s.downloadClients.Calls("", ""))
	if status, refused := s.answer(ctx, t, s.api, http.MethodPut, path, change); status != http.StatusUnprocessableEntity || refused.Code != "validation_failed" || len(s.downloadClients.Calls("", "")) != calls {
		t.Errorf("another origin without the key: %d %+v", status, refused)
	}
}

// checkStoredCredential asks for the categories without the key, as the form of a stored
// client does. At another origin, the key does not go along.
func (s *site) checkStoredCredential(ctx context.Context, t *testing.T, id string, elsewhere any) {
	t.Helper()
	entered := s.newClient("SABnzbd again", "sabnzbd", "", "")
	entered["id"] = id
	s.do(ctx, t, http.StatusOK, "client-check-stored", http.MethodPost, clientsPath+"/check", entered, nil)
	entered["address"] = elsewhere
	calls := len(s.downloadClients.Calls("", ""))
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, clientsPath+"/check", entered); status != http.StatusUnprocessableEntity || refused.Code != "validation_failed" || len(s.downloadClients.Calls("", "")) != calls {
		t.Errorf("a check at another origin without the key: %d %+v", status, refused)
	}
}

// checkClientHealth: the state of each client is in the connections. Somebody changes the
// password at qBittorrent, and two processes of Bloom start at the same time. They try the old
// one once in all, also over a restart, so Bloom is not banned.
func checkClientHealth(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.waitForClients(ctx, t, "all work", map[string]string{"Right NZBGet": "ok", "Right qBittorrent": "ok", "SABnzbd again": "ok"})
	logins := s.downloadClients.Logins()
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	s.downloadClients.ChangePassword("changed-at-the-client")
	second := s.startTwoBlooms(ctx, t)
	want := map[string]string{"Right NZBGet": "ok", "Right qBittorrent": "failed unauthorized", "SABnzbd again": "ok"}
	s.waitForClients(ctx, t, "qBittorrent refuses", want)
	if err := errors.Join(second.Stop(), s.bloom.Stop()); err != nil {
		t.Fatal(err)
	}
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	select {
	case <-time.After(40 * time.Second): // Each client is checked every 30 seconds.
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	s.waitForClients(ctx, t, "after the restart", want)
	refused := s.clientNamed(ctx, t, "Right qBittorrent")
	if tried := s.downloadClients.Logins() - logins; tried != 1 || !refused.LoginRefused {
		t.Errorf("Bloom signed in %d times with the old password, and the client is %+v", tried, refused)
	}
	s.downloadClients.ChangePassword(standin.ClientPassword)
	s.do(ctx, t, http.StatusOK, "client-repaired", http.MethodPost, clientsPath+"/"+refused.ID+"/test", nil, nil)
	if again := s.clientNamed(ctx, t, "Right qBittorrent"); again.LoginRefused {
		t.Errorf("after a good test: %+v", again)
	}
	s.waitForClients(ctx, t, "all work again", map[string]string{"Right NZBGet": "ok", "Right qBittorrent": "ok", "SABnzbd again": "ok"})
}

// startTwoBlooms starts the one of the site and another one on the same database at once.
func (s *site) startTwoBlooms(ctx context.Context, t *testing.T) *harness.Bloom {
	t.Helper()
	folder := filepath.Join(s.evidence, "second")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	second, err := harness.NewBloom(ctx, s.database, folder, slices.Concat(s.proxy, settings)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeIt(t, second.Stop) })
	if err := s.bloom.Migrate(ctx, *binary); err != nil { // So that no start waits for the other one.
		t.Fatal(err)
	}
	started := make(chan error, 2)
	for _, bloom := range []*harness.Bloom{s.bloom, second} {
		go func() { started <- bloom.Start(ctx, *binary) }()
	}
	if err := errors.Join(<-started, <-started); err != nil {
		t.Fatal(err)
	}
	return second
}

func (s *site) waitForClients(ctx context.Context, t *testing.T, name string, want map[string]string) {
	t.Helper()
	s.wait(ctx, t, 2*time.Minute, name, func(ctx context.Context) error {
		var answer struct {
			Items []struct{ Kind, Name, Status, Failure string }
		}
		if err := s.api.Expect(ctx, http.StatusOK, "client-connections", http.MethodGet, "/connections", nil, &answer); err != nil {
			return err
		}
		got := map[string]string{}
		for _, one := range answer.Items {
			if one.Kind == "download_client" {
				got[one.Name] = strings.TrimSpace(one.Status + " " + one.Failure)
			}
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			return fmt.Errorf("the clients are %v, want %v", got, want)
		}
		return nil
	})
}

// checkNoClientCallsWhileOff: IX-1 and its control. The time is 10 minutes with --indexers.
func checkNoClientCallsWhileOff(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.switchModule(ctx, t, "downloaders", false)
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	before := len(s.downloadClients.Calls("", ""))
	select {
	case <-time.After(*moduleOff):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if got := len(s.downloadClients.Calls("", "")) - before; got != 0 {
		t.Errorf("the clients got %d calls in %s", got, *moduleOff)
	}
	s.waitForClients(ctx, t, "nobody watches a client while the module is off", map[string]string{})
	s.switchModule(ctx, t, "downloaders", true)
	s.wait(ctx, t, time.Minute, "each client gets a call", func(context.Context) error {
		for _, path := range []string{"/sabnzbd", "/nzbget", "/qbittorrent"} {
			if !slices.ContainsFunc(s.downloadClients.Calls("", path), func(call standin.Call) bool { return time.Since(call.At) < time.Minute }) {
				return fmt.Errorf("%s got none", path)
			}
		}
		return nil
	})
}

// checkClientSecrets: DL-16. No credential is in a record that can be read, a log, or an
// answer. The same search finds the name of a client.
func checkClientSecrets(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	secrets := []string{standin.ClientKey, standin.ClientNZBKey, standin.ClientPassword}
	holds := func(text string) bool {
		return slices.ContainsFunc(secrets, func(secret string) bool { return strings.Contains(text, secret) })
	}
	named := false
	for table, content := range s.snapshot(ctx, t) {
		for _, row := range content.Rows {
			for column, value := range row {
				if holds(value) {
					t.Errorf("%s.%s has a credential", table, column)
				}
				named = named || strings.Contains(value, "SABnzbd again")
			}
		}
	}
	files := 0
	err := filepath.WalkDir(s.evidence, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.HasSuffix(path, "-calls.json") { // The stand-ins keep what they got.
			return err
		}
		content, err := os.ReadFile(path)
		files++
		if holds(string(content)) {
			t.Errorf("%s has a credential", filepath.Base(path))
		}
		return err
	})
	if err != nil || files < 5 || !named {
		t.Errorf("read %d files (%v), and the records name the client: %t", files, err, named)
	}
}

// checkClientsAfterReturn: the older version kept the client, and made no call to it.
func checkClientsAfterReturn(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	before := find(state.before["download_clients"], "name", "New client")
	after := find(s.snapshot(ctx, t)["download_clients"], "name", "New client")
	for column, value := range before {
		if column == "next_look_at" || column == "look_number" { // Bloom asks the client again.
			continue
		}
		if after[column] != value {
			t.Errorf("%s of the client was %s, and is now %s", column, value, after[column])
		}
	}
	onOlder := slices.ContainsFunc(s.downloadClients.Calls("", ""), func(call standin.Call) bool {
		return call.At.After(state.backAt) && call.At.Before(state.forwardAt)
	})
	if before == nil || onOlder && !olderHasClients(t) {
		t.Errorf("the client was stored: %t, and the older version called it: %t", before != nil, onOlder)
	}
	s.do(ctx, t, http.StatusOK, "client-after-return", http.MethodPost, clientsPath+"/"+text(before["id"])+"/test", nil, nil)
}

// olderHasClients reads the name of the path, because these routes did not write it out at first.
func olderHasClients(t *testing.T) bool {
	t.Helper()
	source, err := os.ReadFile(*routes)
	if err != nil {
		t.Fatal(err)
	}
	return olderHas(t, clientsPath) || strings.Contains(string(source), "path: downloadClientsRoute")
}
