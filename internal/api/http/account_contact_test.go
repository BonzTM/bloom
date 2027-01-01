package http

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/notify"
)

const (
	contactTestEmail   = "mia@mail.example.com"
	contactTestDiscord = "80351110224678912"
	ownContactPath     = "/api/v1/me/contact"
	ownEmailPath       = ownContactPath + "/email"
	confirmEmailPath   = ownEmailPath + "/confirm"
)

// contactMail stands in for the mail server behind an email channel.
type contactMail struct {
	sent []core.RenderedNotification
	err  error
}

func (m *contactMail) Channel(context.Context, string) (core.NotificationRegistration, core.NotificationChannel, error) {
	return core.NotificationRegistration{Kind: core.NotificationKindEmail}, m, nil
}

func (m *contactMail) Send(_ context.Context, message core.RenderedNotification) error {
	m.sent = append(m.sent, message)
	return m.err
}

func (*contactMail) Probe(context.Context) error { return nil }
func (*contactMail) Kind() core.NotificationKind { return core.NotificationKindEmail }

var confirmationLink = regexp.MustCompile(`https://bloom\.example\.test/confirm-email/([A-Z2-7]+)\n`)

// code returns the code of the newest link.
func (m *contactMail) code(t *testing.T) string {
	t.Helper()
	if len(m.sent) == 0 {
		t.Fatal("no message was sent")
	}
	match := confirmationLink.FindStringSubmatch(m.sent[len(m.sent)-1].PlainBody)
	if match == nil {
		t.Fatalf("no link in %q", m.sent[len(m.sent)-1].PlainBody)
	}
	return match[1]
}

func newTestContacts(h *authorityHarness) *notify.ContactService {
	h.t.Helper()
	store, err := db.NewAccountContactStore(h.pool, config.DriverSQLite)
	h.must(err)
	channels, _, _, _, _, _, err := db.NewNotificationStores(h.pool, config.DriverSQLite)
	h.must(err)
	contacts, err := notify.NewContactService(notify.ContactDependencies{
		Contacts: store, Channels: channels, Resolver: h.mail, Clock: h.clock, PublicURL: "https://bloom.example.test",
	})
	h.must(err)
	return contacts
}

func (h *authorityHarness) addEmailChannel() {
	h.t.Helper()
	_, writer, _, _, _, _, err := db.NewNotificationStores(h.pool, config.DriverSQLite)
	h.must(err)
	now := h.clock.Now()
	id, err := core.NewID()
	h.must(err)
	h.must(writer.CreateNotificationChannel(h.t.Context(), core.NotificationRecord{
		ID: id, Kind: core.NotificationKindEmail, Name: "Mail", Target: "mail.example.test", Enabled: true,
		Settings: core.NotificationSettings{
			SMTPPort: 587, TLSMode: core.NotificationTLSStartTLS, AuthMode: core.NotificationAuthPlain,
			Username: "bloom", FromAddress: "bloom@example.test", Recipients: []string{"team@example.test"},
		},
		Subscriptions: []core.RequestEventType{core.RequestEventAvailable}, CreatedAt: now, UpdatedAt: now,
		SecretCiphertext: []byte("sealed"), KeyID: "key-1",
	}))
}

func (h *authorityHarness) contact(cookie *http.Cookie) ownContactResponse {
	h.t.Helper()
	return decodeBody[ownContactResponse](h.t, h.want(h.call(http.MethodGet, ownContactPath, nil, cookie), http.StatusOK, ""))
}

func TestAC5PersonConfirmsSeesAndRemovesTheirOwnContact(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	mia := h.addAccount("mia", "member")
	h.addAccount("leo", "member")
	owner, member, other := h.login("owner"), h.login("mia"), h.login("leo")
	h.want(h.call(http.MethodPut, ownEmailPath, enterEmailRequest{contactTestEmail}, member), http.StatusServiceUnavailable, codeEmailNotConfigured)
	h.addEmailChannel()

	h.want(h.call(http.MethodPut, ownEmailPath, enterEmailRequest{contactTestEmail}, member), http.StatusOK, "")
	if got := h.contact(member); got.Email != "" || got.PendingEmail != contactTestEmail || got.PendingExpiresAt == nil || !got.EmailAvailable {
		t.Fatalf("waiting contact = %+v", got)
	}
	if sent := h.mail.sent; len(sent) != 1 || sent[0].Recipient != contactTestEmail {
		t.Fatalf("sent = %+v, want one link to the entered address", sent)
	}
	code := h.mail.code(t)
	h.want(h.call(http.MethodPost, confirmEmailPath, confirmEmailRequest{code}, other), http.StatusNotFound, codeNotFound)
	h.want(h.call(http.MethodPost, confirmEmailPath, confirmEmailRequest{code}, member), http.StatusOK, "")
	h.want(h.call(http.MethodPost, confirmEmailPath, confirmEmailRequest{code}, member), http.StatusNotFound, codeNotFound)
	discordPath := "/api/v1/accounts/" + mia.ID + "/discord"
	set := h.want(h.call(http.MethodPut, discordPath, discordIDBody{contactTestDiscord}, owner), http.StatusOK, "")
	if got := h.contact(member); got.Email != contactTestEmail || got.PendingEmail != "" || got.DiscordID != contactTestDiscord {
		t.Fatalf("confirmed contact = %+v", got)
	}
	account := h.want(h.call(http.MethodGet, "/api/v1/accounts/"+mia.ID, nil, owner), http.StatusOK, "")
	for name, body := range map[string]string{"Discord answer": set.Body.String(), "account answer": account.Body.String()} {
		if strings.Contains(body, contactTestEmail) {
			t.Errorf("the %s shows the address to an operator: %s", name, body)
		}
	}
	if got := h.contact(other); got.Email+got.PendingEmail+got.DiscordID != "" {
		t.Fatalf("another account sees %+v", got)
	}
	h.want(h.call(http.MethodDelete, ownEmailPath, nil, member), http.StatusNoContent, "")
	h.want(h.call(http.MethodDelete, ownContactPath+"/discord", nil, member), http.StatusNoContent, "")
	if got := h.contact(member); got.Email+got.DiscordID != "" {
		t.Fatalf("removed contact = %+v", got)
	}
	h.findAudit(auditEmailConfirm)
	h.assertNoSecrets(contactTestEmail, contactTestDiscord, code)
}

func TestAC5AC13AnotherAccountCannotReadOrChangeAContact(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addEmailChannel()
	h.addAccount("owner", "owner")
	mia := h.addAccount("mia", "member")
	h.addAccount("leo", "member")
	owner, other := h.login("owner"), h.login("leo")
	path := "/api/v1/accounts/" + mia.ID + "/discord"
	h.want(h.call(http.MethodPut, path, discordIDBody{contactTestDiscord}, owner), http.StatusOK, "")
	for _, call := range []struct {
		method string
		body   any
	}{{http.MethodGet, nil}, {http.MethodPut, discordIDBody{"80351110224678999"}}, {http.MethodDelete, nil}} {
		denied := h.want(h.call(call.method, path, call.body, other), http.StatusForbidden, codeForbidden)
		if strings.Contains(denied.Body.String(), contactTestDiscord) {
			t.Errorf("%s shows the ID: %s", call.method, denied.Body)
		}
	}
	got := decodeBody[discordIDBody](t, h.want(h.call(http.MethodGet, path, nil, owner), http.StatusOK, ""))
	if got.DiscordID != contactTestDiscord {
		t.Fatalf("Discord ID = %q after refused changes", got.DiscordID)
	}
	h.want(h.call(http.MethodPut, path, discordIDBody{"@everyone"}, owner), http.StatusUnprocessableEntity, codeValidationFailed)
	h.want(h.call(http.MethodPut, "/api/v1/accounts/"+authorityServerID+"/discord", discordIDBody{contactTestDiscord}, owner), http.StatusNotFound, codeNotFound)
	h.want(h.call(http.MethodDelete, path, nil, owner), http.StatusNoContent, "")
}

// The mention shows others who reported, so it is off at first. Only the person
// changes the choice, and always both parts of it.
func TestAC6PersonChoosesHowTheyHearAboutTheirReport(t *testing.T) {
	const path = ownContactPath + "/problem-reports"
	h := newAuthorityHarness(t)
	h.addAccount("owner", "owner")
	h.addAccount("mia", "member")
	h.addAccount("leo", "member")
	member, other := h.login("mia"), h.login("leo")
	assertChoice := func(cookie *http.Cookie, emails, mentions bool) {
		t.Helper()
		if got := h.contact(cookie); got.ProblemEmails != emails || got.ProblemMentions != mentions {
			t.Fatalf("choice = %t, %t; want %t, %t", got.ProblemEmails, got.ProblemMentions, emails, mentions)
		}
	}
	assertChoice(member, true, false)
	for _, body := range []any{
		map[string]any{},
		map[string]any{"problem_emails": false},
		map[string]any{"problem_mentions": true},
		map[string]any{"problem_emails": nil, "problem_mentions": true},
	} {
		h.want(h.call(http.MethodPut, path, body, member), http.StatusUnprocessableEntity, codeValidationFailed)
		assertChoice(member, true, false)
	}
	for _, want := range [][2]bool{{false, true}, {false, false}, {true, true}} {
		h.want(h.call(http.MethodPut, path, problemContactsRequest{Emails: &want[0], Mentions: &want[1]}, member), http.StatusOK, "")
		assertChoice(member, want[0], want[1])
		assertChoice(other, true, false)
	}
}

func TestAC13OwnContactNeedsItsPermission(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addEmailChannel()
	h.addAccount("owner", "owner")
	h.want(h.call(http.MethodPost, "/api/v1/roles", roleRequest{
		Name: "kiosk", Permissions: []core.Permission{core.PermissionStatsReadOwn},
	}, h.login("owner")), http.StatusCreated, "")
	h.addAccount("kiosk", "kiosk")
	kiosk := h.login("kiosk")
	for _, call := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, ownContactPath, nil},
		{http.MethodPut, ownEmailPath, enterEmailRequest{contactTestEmail}},
		{http.MethodPost, confirmEmailPath, confirmEmailRequest{testInviteCode}},
		{http.MethodDelete, ownEmailPath, nil},
		{http.MethodDelete, ownContactPath + "/discord", nil},
	} {
		h.want(h.call(call.method, call.path, call.body, kiosk), http.StatusForbidden, codeForbidden)
	}
	if len(h.mail.sent) != 0 {
		t.Fatal("a refused request sent a message")
	}
}

func TestAC5ConfirmationExpiresAndIsRateLimited(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addEmailChannel()
	h.addAccount("mia", "member")
	member := h.login("mia")
	h.want(h.call(http.MethodPut, ownEmailPath, enterEmailRequest{"Mia <mia@example.com>"}, member), http.StatusUnprocessableEntity, codeValidationFailed)
	h.want(h.call(http.MethodPost, confirmEmailPath, confirmEmailRequest{"guess"}, member), http.StatusNotFound, codeNotFound)
	// The harness allows 20 attempts and adds one each minute.
	for range 20 {
		h.want(h.call(http.MethodPut, ownEmailPath, enterEmailRequest{contactTestEmail}, member), http.StatusOK, "")
	}
	limited := h.want(h.call(http.MethodPut, ownEmailPath, enterEmailRequest{"other@example.com"}, member), http.StatusTooManyRequests, codeRateLimited)
	if limited.Header().Get("Retry-After") == "" || len(h.mail.sent) != 20 {
		t.Fatalf("limited = %v after %d messages", limited.Header(), len(h.mail.sent))
	}
	h.clock.Advance(core.EmailConfirmationLifetime)
	h.want(h.call(http.MethodPost, confirmEmailPath, confirmEmailRequest{h.mail.code(t)}, h.login("mia")), http.StatusNotFound, codeNotFound)
}

func TestAC5FailedConfirmationMailLeavesNothingWaiting(t *testing.T) {
	h := newAuthorityHarness(t)
	h.addEmailChannel()
	h.addAccount("mia", "member")
	member := h.login("mia")
	h.mail.err = &core.NotificationError{Kind: core.NotificationRejected, Operation: "recipient"}
	h.want(h.call(http.MethodPut, ownEmailPath, enterEmailRequest{contactTestEmail}, member), http.StatusBadGateway, codeNotificationFailure)
	if got := h.contact(member); got.PendingEmail != "" {
		t.Fatalf("contact after a failed message = %+v", got)
	}
	h.assertNoSecrets(contactTestEmail)
}

func TestAC5LimitedManagerCannotChangeTheContactOfAnOwner(t *testing.T) {
	h := newAuthorityHarness(t)
	boss := h.addAccount("owner", "owner")
	owner := h.login("owner")
	h.want(h.call(http.MethodPost, "/api/v1/roles", roleRequest{
		Name: "desk", Permissions: []core.Permission{core.PermissionUsersManage},
	}, owner), http.StatusCreated, "")
	desk := h.addAccount("desk", "desk")
	manager, path := h.login("desk"), "/api/v1/accounts/"+boss.ID+"/discord"
	h.want(h.call(http.MethodPut, path, discordIDBody{contactTestDiscord}, owner), http.StatusOK, "")
	h.want(h.call(http.MethodPut, path, discordIDBody{"80351110224678999"}, manager), http.StatusForbidden, codePermissionNotHeld)
	h.want(h.call(http.MethodDelete, path, nil, manager), http.StatusForbidden, codePermissionNotHeld)
	if got := decodeBody[discordIDBody](t, h.call(http.MethodGet, path, nil, owner)); got.DiscordID != contactTestDiscord {
		t.Fatalf("Discord ID = %q after refused changes", got.DiscordID)
	}
	// The manager can change an account that holds no more than they do.
	h.want(h.call(http.MethodPut, "/api/v1/accounts/"+desk.ID+"/discord", discordIDBody{contactTestDiscord}, manager), http.StatusOK, "")
}

func TestAC5SingleSignOnNeverStoresAConfirmationCode(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{
		"/confirm-email/ABCDEFGH": "/notifications", "/Confirm-Email/ABCDEFGH?x=1": "/notifications",
		"/requests/movies/949": "/requests/movies/949", "/": "/",
	} {
		if got := withoutConfirmationCode(path); got != want {
			t.Errorf("return path for %q = %q, want %q", path, got, want)
		}
	}
}
