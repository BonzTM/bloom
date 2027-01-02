package indexer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/secrets"
)

const (
	// ticketPurpose keeps a sealed ticket apart from every secret of a site.
	ticketPurpose = "indexer-site-picture"
	// ticketTime is a limit of Bloom. A site can end its picture earlier.
	ticketTime = 10 * time.Minute
	// maxAnswer is longer than what a picture shows.
	maxAnswer = 100
	// ticketFrame is more than a ticket has beside the form, with its seal.
	ticketFrame = 1<<10 + maxTicketPass
	// maxTicketPass is longer than most passes for a bot check. Without it in the ticket, the
	// helper opens the page once more.
	maxTicketPass = 3 << 10
	// longestTicket is the length of a ticket with the longest form, which is base64 in it.
	longestTicket = ((core.MaxIndexerPictureForm+2)/3*4 + ticketFrame + 2) / 3 * 4
	// newSite stands for a site that is not stored yet, so each check of it has another ID.
	newSite = "new"
)

// This does not compile when a person could not send the longest ticket back.
const _ = uint(core.MaxIndexerPictureTicket - longestTicket)

// pictured is a client whose site can show a picture at its login.
type pictured interface {
	HasPicture() bool
	// ShowPicture makes the next sign-in return the picture as a *core.IndexerPictureError, and
	// AnswerPicture makes it send the login with what a person has read in one.
	ShowPicture()
	AnswerPicture(form []byte, text string) error
}

func picturedOf(client SiteClient) (pictured, bool) {
	if stored, ok := client.(*sessionClient); ok {
		client = stored.SiteClient
	}
	shows, ok := client.(pictured)
	return shows, ok && shows.HasPicture()
}

// PictureWish comes from a person who can be shown a picture. Its zero value is from nobody.
type PictureWish struct {
	AccountID string
	// Ticket is the one of the picture that Answer is for. Both are empty at first.
	Ticket, Answer string
}

// PictureError is what a person gets in place of a check: the site wants them to read a
// picture first. Nothing was sent.
type PictureError struct {
	core.IndexerPictureError

	// Ticket belongs to the picture, and comes back with the answer. Nobody else can read it.
	Ticket string
	// SendingsLeft is how many answers can go out before Bloom stops for a day. It is 0 for a
	// site that is not stored, because nobody counts them there.
	SendingsLeft int
}

// loginWish is what a person wants of a sign-in, about one site.
type loginWish struct {
	PictureWish

	// confirmed says that a refused login shall go out again.
	confirmed bool
	// about is the site of the ticket. It has no ID when it is not stored yet.
	about core.IndexerSite
	// left is for PictureError.
	left int
}

// ticket is what the site has to get back with the answer, and who it is for. It has no name,
// no password, and no code.
type ticket struct {
	AccountID  string    `json:"account_id"`
	Connection int64     `json:"connection"`
	Version    string    `json:"version"`
	Ends       time.Time `json:"ends"`
	Form       []byte    `json:"form"`
	// Pass is the one for the bot check of a site that is not stored yet.
	Pass *ticketPass `json:"pass,omitempty"`
}

// signInAs sends the login once. For a person, a site with a picture shows it first.
func (s *Service) signInAs(ctx context.Context, client SiteClient, wish loginWish) (sent bool, err error) {
	signs, ok := signerOf(client)
	if !ok {
		return false, errors.New("the client of the indexer site takes no password")
	}
	shows, hasPicture := picturedOf(client)
	if hasPicture && wish.AccountID != "" {
		if opened := s.openTicket(wish); opened == nil || shows.AnswerPicture(opened.Form, wish.Answer) != nil {
			shows.ShowPicture()
		} else {
			useTicketPass(client, opened.Pass)
		}
	}
	sent, err = signs.SignIn(ctx)
	if picture, ok := errors.AsType[*core.IndexerPictureError](err); ok {
		return false, s.withTicket(picture, wish, passForTicket(client))
	}
	return sent, err
}

// openTicket returns nil for every ticket that does not fit. Then the person gets another picture.
func (s *Service) openTicket(wish loginWish) *ticket {
	answer := strings.TrimSpace(wish.Answer)
	if answer == "" || utf8.RuneCountInString(answer) > maxAnswer || len(wish.Ticket) > core.MaxIndexerPictureTicket {
		return nil
	}
	sealed, err := base64.RawURLEncoding.DecodeString(wish.Ticket)
	if err != nil {
		return nil
	}
	text, err := s.Cipher.Decrypt(sealed, ticketContext(wish.about))
	if err != nil {
		return nil
	}
	var opened ticket
	if err = json.Unmarshal(text, &opened); err != nil {
		return nil
	}
	expected := s.ticketOf(wish)
	if opened.AccountID != expected.AccountID || opened.Connection != expected.Connection || opened.Version != expected.Version || !s.now().Before(opened.Ends) {
		return nil
	}
	return &opened
}

func (s *Service) withTicket(picture *core.IndexerPictureError, wish loginWish, pass *ticketPass) error {
	made := s.ticketOf(wish)
	made.Form, made.Pass = picture.Form, pass
	text, err := json.Marshal(made)
	if err != nil {
		return fmt.Errorf("write the ticket of a picture: %w", err)
	}
	sealed, err := s.Cipher.Encrypt(text, ticketContext(wish.about))
	if err != nil {
		return fmt.Errorf("seal the ticket of a picture: %w", err)
	}
	shown := *picture
	shown.Form = nil // It is in the ticket, which nobody else can read.
	return &PictureError{
		IndexerPictureError: shown, Ticket: base64.RawURLEncoding.EncodeToString(sealed), SendingsLeft: wish.left,
	}
}

func (s *Service) ticketOf(wish loginWish) ticket {
	return ticket{
		AccountID: wish.AccountID, Connection: wish.about.Connection, Version: wish.about.Definition.Version, Ends: s.now().Add(ticketTime),
	}
}

// ticketContext binds a ticket to the site, its definition, and its origin, as a session.
func ticketContext(site core.IndexerSite) secrets.Context {
	bound := sessionContext(site)
	bound.Purpose = ticketPurpose
	if bound.RecordID == "" {
		bound.RecordID = newSite
	}
	return bound
}

// sendingsLeft is how often the login can still go out in this day without a success.
func (s *Service) sendingsLeft(ctx context.Context, siteID string) (int, error) {
	left := maxUnsureSignIns
	for kind, limit := range map[core.IndexerUseKind]int{core.IndexerUseUnsure: maxUnsureSignIns, core.IndexerUseSignIn: maxSignIns} {
		used := 0
		for used < limit {
			until, err := s.Store.IndexerLimitUntil(ctx, siteID, kind, used+1, s.now())
			if err != nil {
				return 0, err
			}
			if until.IsZero() {
				break
			}
			used++
		}
		left = min(left, limit-used)
	}
	return left, nil
}
