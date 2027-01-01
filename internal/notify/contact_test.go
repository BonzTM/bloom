package notify

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// contactStore keeps nothing: these tests are about which channel sends a link.
type contactStore struct{ entered int }

func (*contactStore) GetAccountContact(context.Context, string, time.Time) (core.AccountContact, error) {
	return core.AccountContact{}, nil
}

func (s *contactStore) ReplaceEmailConfirmation(context.Context, core.EmailConfirmation, [sha256.Size]byte) error {
	s.entered++
	return nil
}

func (*contactStore) ConfirmEmail(context.Context, string, [sha256.Size]byte, time.Time) error {
	return core.ErrNotFound
}

func (*contactStore) DropEmailConfirmation(context.Context, string, [sha256.Size]byte) error {
	return nil
}
func (*contactStore) RemoveEmail(context.Context, string, time.Time) error          { return nil }
func (*contactStore) SetDiscordID(context.Context, string, string, time.Time) error { return nil }

func (*contactStore) SetProblemContacts(context.Context, string, core.ProblemContacts, time.Time) error {
	return nil
}

func TestContactNeedsAnEnabledEmailChannelAndAPublicAddress(t *testing.T) {
	t.Parallel()
	email := core.NotificationRegistration{ID: "00000000-0000-4000-8000-000000000041", Kind: core.NotificationKindEmail, Enabled: true}
	disabled, webhook := email, email
	disabled.Enabled, webhook.Kind = false, core.NotificationKindWebhook
	for name, test := range map[string]struct {
		channel   core.NotificationRegistration
		publicURL string
		want      error
	}{
		"email channel":    {email, "https://bloom.example.test", nil},
		"disabled channel": {disabled, "https://bloom.example.test", core.ErrNoEmailChannel},
		"other kind":       {webhook, "https://bloom.example.test", core.ErrNoEmailChannel},
		"no public URL":    {email, "", core.ErrNoEmailChannel},
	} {
		store := &contactStore{}
		service, err := NewContactService(ContactDependencies{
			Contacts: store, Channels: &serviceStore{record: core.NotificationRecord{NotificationRegistration: test.channel}},
			Resolver: workerResolver{channel: &workerChannel{}}, Clock: fixedServiceClock{time.Unix(1_800_000_000, 0)},
			PublicURL: test.publicURL,
		})
		if err != nil {
			t.Fatalf("NewContactService: %v", err)
		}
		_, available, err := service.Contact(t.Context(), contactAccount)
		if err != nil || available != (test.want == nil) {
			t.Errorf("%s: available = %t, %v", name, available, err)
		}
		if err := service.EnterEmail(t.Context(), contactAccount, "mia@example.com"); !errors.Is(err, test.want) || (store.entered == 1) != (test.want == nil) {
			t.Errorf("%s: EnterEmail = %v after %d stored links", name, err, store.entered)
		}
	}
}

const contactAccount = "00000000-0000-4000-8000-000000000042"
