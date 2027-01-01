package http

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
)

// accountContacts reads and changes where Bloom can reach one person.
type accountContacts interface {
	Contact(ctx context.Context, accountID string) (core.AccountContact, bool, error)
	EnterEmail(ctx context.Context, accountID, email string) error
	ConfirmEmail(ctx context.Context, accountID, code string) error
	RemoveEmail(ctx context.Context, accountID string) error
	RemoveDiscordID(ctx context.Context, accountID string) error
	SetProblemContacts(ctx context.Context, accountID string, choice core.ProblemContacts) error
}

type ownContactResponse struct {
	Email            string     `json:"email"`
	PendingEmail     string     `json:"pending_email"`
	PendingExpiresAt *time.Time `json:"pending_expires_at,omitempty"`
	DiscordID        string     `json:"discord_id"`
	EmailAvailable   bool       `json:"email_available"`
	ProblemEmails    bool       `json:"problem_emails"`
	ProblemMentions  bool       `json:"problem_mentions"`
}

type enterEmailRequest struct {
	Email string `json:"email"`
}

type confirmEmailRequest struct {
	Code string `json:"code"`
}

type problemContactsRequest struct {
	Emails   *bool `json:"problem_emails"`
	Mentions *bool `json:"problem_mentions"`
}

type discordIDBody struct {
	DiscordID string `json:"discord_id"`
}

const (
	auditEmailEnter     = "account_contact.email_enter"
	auditEmailConfirm   = "account_contact.email_confirm"
	auditEmailRemove    = "account_contact.email_remove"
	auditDiscordSet     = "account_contact.discord_set"
	auditDiscordRemove  = "account_contact.discord_remove"
	auditProblemContact = "account_contact.problem_contacts_set"
	maxConfirmCodeBytes = 128
)

func (s *Server) handleGetOwnContact(w http.ResponseWriter, r *http.Request) {
	account, _ := accountFrom(r.Context())
	s.writeOwnContact(w, r, account.ID)
}

func (s *Server) writeOwnContact(w http.ResponseWriter, r *http.Request, accountID string) {
	contact, emailAvailable, err := s.contacts.Contact(r.Context(), accountID)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	response := ownContactResponse{
		Email: contact.Email, PendingEmail: contact.PendingEmail,
		DiscordID: contact.DiscordID, EmailAvailable: emailAvailable,
		ProblemEmails: contact.ProblemContacts.Email, ProblemMentions: contact.ProblemContacts.Mention,
	}
	if contact.PendingEmail != "" {
		response.PendingExpiresAt = &contact.PendingExpiresAt
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

// handleEnterOwnEmail sends a one-time link. The limits are per account and per
// address, so that Bloom cannot be used to fill somebody's mailbox.
func (s *Server) handleEnterOwnEmail(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[enterEmailRequest](s, w, r)
	if !ok {
		return
	}
	if !core.ValidEmail(request.Email) {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "email", Code: "invalid", Message: "must be one email address"}})
		return
	}
	account, _ := accountFrom(r.Context())
	if !s.allowContactAttempt(w, r, auditEmailEnter, "email-account:"+account.ID, "email-address:"+strings.ToLower(request.Email)) {
		return
	}
	err := s.contacts.EnterEmail(r.Context(), account.ID, request.Email)
	s.writeContactChange(w, r, auditEmailEnter, account.ID, err, s.writeOwnContact)
}

// handleConfirmOwnEmail answers a dead link and the link of another account alike.
func (s *Server) handleConfirmOwnEmail(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[confirmEmailRequest](s, w, r)
	if !ok {
		return
	}
	if request.Code == "" || len(request.Code) > maxConfirmCodeBytes {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "code", Code: "invalid", Message: "must be the code of a confirmation link"}})
		return
	}
	account, _ := accountFrom(r.Context())
	if !s.allowContactAttempt(w, r, auditEmailConfirm, "confirm-ip:"+clientIP(r, s.trustedProxyCIDRs), "confirm-code:"+request.Code) {
		return
	}
	err := s.contacts.ConfirmEmail(r.Context(), account.ID, request.Code)
	s.writeContactChange(w, r, auditEmailConfirm, account.ID, err, s.writeOwnContact)
}

// allowContactAttempt uses the settings that bound password reset links. The
// second key is personal or secret, so the limiter keeps only its digest.
func (s *Server) allowContactAttempt(w http.ResponseWriter, r *http.Request, action, key, secretKey string) bool {
	digest := sha256.Sum256([]byte(secretKey))
	allowed, retry := s.contactLimiter.allow(key, "contact:"+hex.EncodeToString(digest[:]))
	if allowed {
		return true
	}
	account, _ := accountFrom(r.Context())
	s.auditAuthority(r, action, accountResource(account.ID), "", errRateLimited)
	seconds := max(1, int((retry+time.Second-1)/time.Second))
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeError(w, r, s.logger, errRateLimited)
	return false
}

func (s *Server) handleRemoveOwnEmail(w http.ResponseWriter, r *http.Request) {
	account, _ := accountFrom(r.Context())
	err := s.contacts.RemoveEmail(r.Context(), account.ID)
	s.writeContactChange(w, r, auditEmailRemove, account.ID, err, writeNoContact)
}

func (s *Server) handleRemoveOwnDiscordID(w http.ResponseWriter, r *http.Request) {
	account, _ := accountFrom(r.Context())
	err := s.contacts.RemoveDiscordID(r.Context(), account.ID)
	s.writeContactChange(w, r, auditDiscordRemove, account.ID, err, writeNoContact)
}

// handleSetOwnProblemContacts needs both choices, so that a missing one never
// changes what the person chose.
func (s *Server) handleSetOwnProblemContacts(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[problemContactsRequest](s, w, r)
	if !ok {
		return
	}
	var fields []httputil.FieldError
	if request.Emails == nil {
		fields = append(fields, httputil.FieldError{Field: "problem_emails", Code: "required", Message: "must be true or false"})
	}
	if request.Mentions == nil {
		fields = append(fields, httputil.FieldError{Field: "problem_mentions", Code: "required", Message: "must be true or false"})
	}
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	account, _ := accountFrom(r.Context())
	err := s.contacts.SetProblemContacts(r.Context(), account.ID, core.ProblemContacts{Email: *request.Emails, Mention: *request.Mentions})
	s.writeContactChange(w, r, auditProblemContact, account.ID, err, s.writeOwnContact)
}

func (s *Server) handleGetAccountDiscordID(w http.ResponseWriter, r *http.Request) {
	if id, ok := s.uuidPathValue(w, r, "id"); ok {
		s.writeAccountDiscordID(w, r, id)
	}
}

// writeAccountDiscordID never shows the email address: only its owner needs it.
func (s *Server) writeAccountDiscordID(w http.ResponseWriter, r *http.Request, accountID string) {
	contact, _, err := s.contacts.Contact(r.Context(), accountID)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, discordIDBody{DiscordID: contact.DiscordID})
}

func (s *Server) handleSetAccountDiscordID(w http.ResponseWriter, r *http.Request) {
	id, ok := s.uuidPathValue(w, r, "id")
	if !ok {
		return
	}
	request, ok := decodeRequest[discordIDBody](s, w, r)
	if !ok {
		return
	}
	if !core.ValidDiscordID(request.DiscordID) {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "discord_id", Code: "invalid", Message: "must be a Discord user ID of 17 to 20 digits"}})
		return
	}
	actor, _ := accountFrom(r.Context())
	err := s.accountDiscord.SetAccountDiscordID(r.Context(), actor.ID, id, request.DiscordID, s.clockNow())
	s.writeContactChange(w, r, auditDiscordSet, id, err, s.writeAccountDiscordID)
}

func (s *Server) handleRemoveAccountDiscordID(w http.ResponseWriter, r *http.Request) {
	id, ok := s.uuidPathValue(w, r, "id")
	if !ok {
		return
	}
	actor, _ := accountFrom(r.Context())
	err := s.accountDiscord.SetAccountDiscordID(r.Context(), actor.ID, id, "", s.clockNow())
	s.writeContactChange(w, r, auditDiscordRemove, id, err, writeNoContact)
}

// writeContactChange audits who changed whose contact, without the contact.
func (s *Server) writeContactChange(
	w http.ResponseWriter, r *http.Request, action, accountID string, err error,
	answer func(http.ResponseWriter, *http.Request, string),
) {
	s.auditAuthority(r, action, accountResource(accountID), "", err)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	answer(w, r, accountID)
}

func writeNoContact(w http.ResponseWriter, _ *http.Request, _ string) {
	w.WriteHeader(http.StatusNoContent)
}
