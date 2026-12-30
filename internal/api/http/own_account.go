package http

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const ownSessionIDCharacters = 32

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
	// UnlinkMediaServerIDs names links to remove with the change, for a person who
	// thinks that someone else linked a media user.
	UnlinkMediaServerIDs []string `json:"unlink_media_server_ids"`
}

// recentSignIn is how long after proving a credential a person without a Bloom
// password may link a media user.
const recentSignIn = 10 * time.Minute

type linkOwnMediaUserRequest struct {
	Username        string `json:"username"`
	Password        string `json:"password"`
	CurrentPassword string `json:"current_password"`
}

type ownSessionResponse struct {
	ID        string     `json:"id"`
	UserAgent string     `json:"user_agent"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	ExpiresAt time.Time  `json:"expires_at"`
	Current   bool       `json:"current"`
}

type ownSessionsResponse struct {
	Items []ownSessionResponse `json:"items"`
}

func (s *Server) handleOwnAccount(w http.ResponseWriter, r *http.Request) {
	account, _ := accountFrom(r.Context())
	s.writeOwnAccount(w, r, account.ID)
}

// writeOwnAccount leaves out links that serve no data: the holder must not learn
// from an old username match who else has their name.
func (s *Server) writeOwnAccount(w http.ResponseWriter, r *http.Request, accountID string) {
	account, err := s.accountAdmin.GetAdminAccount(r.Context(), accountID)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	account.MediaUsers = slices.DeleteFunc(account.MediaUsers, func(link core.AccountMediaUser) bool {
		return !link.ServesData()
	})
	writeJSON(w, r, s.logger, http.StatusOK, adminAccountDTO(account, accountID))
}

// handleChangeOwnPassword requires the current password, so that an unlocked
// browser is not enough to take the account, and ends every other session.
func (s *Server) handleChangeOwnPassword(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[changePasswordRequest](s, w, r)
	if !ok {
		return
	}
	if fields := request.validate(); len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	account, _ := accountFrom(r.Context())
	if !s.allowPasswordCheck(w, r, account, "account.password_change") {
		return
	}
	defer s.releasePasswordVerification()
	updated, err := s.changePassword(r.Context(), account, request)
	s.auditAuthority(r, "account.password_change", accountResource(account.ID), "", err)
	if err != nil {
		s.writeAuthorityError(w, r, err)
		return
	}
	// The person has just proved the Bloom password, so the new session rests on it
	// and no longer on a media-server sign-in.
	if err = s.putAccountSession(r, updated, core.MediaSession{}); err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (request changePasswordRequest) validate() []httputil.FieldError {
	fields := make([]httputil.FieldError, 0, 2)
	if request.CurrentPassword == "" || len(request.CurrentPassword) > core.MaxPasswordBytes {
		fields = append(fields, httputil.FieldError{Field: "current_password", Code: "invalid", Message: "current password is required"})
	}
	if len(request.UnlinkMediaServerIDs) > core.MaxAccountMediaUsers ||
		slices.ContainsFunc(request.UnlinkMediaServerIDs, func(id string) bool { return !core.ValidID(id) }) {
		fields = append(fields, httputil.FieldError{Field: "unlink_media_server_ids", Code: "invalid", Message: "must list media server ids"})
	}
	if err := core.ValidateNewPassword(request.NewPassword); err != nil {
		fields = append(fields, httputil.FieldError{Field: "new_password", Code: "invalid", Message: err.Error()})
	}
	return fields
}

// allowPasswordCheck applies the sign-in limits, because the current password
// could be guessed here as well. The caller releases the slot on success.
func (s *Server) allowPasswordCheck(
	w http.ResponseWriter, r *http.Request, account core.Account, action string,
) bool {
	attempt := loginAttempt{
		provider: telemetry.AuditProviderLocal, ip: clientIP(r, s.trustedProxyCIDRs),
		actor: account.ID, action: action,
	}
	if !s.acquirePasswordVerification() {
		s.writeAuthenticationBusy(w, r, attempt)
		return false
	}
	if allowed, retry := s.loginLimiter.allow("ip:"+attempt.ip, "username:"+account.Username); !allowed {
		s.releasePasswordVerification()
		s.writeRateLimited(w, r, attempt, retry)
		return false
	}
	return true
}

func (s *Server) changePassword(
	ctx context.Context, account core.Account, request changePasswordRequest,
) (core.Account, error) {
	if account.PasswordHash == nil {
		return core.Account{}, core.ErrNoLocalPassword
	}
	current, err := s.proveCurrentPassword(ctx, account, request.CurrentPassword)
	if err != nil {
		return core.Account{}, err
	}
	hash, err := core.HashPassword(request.NewPassword)
	if err != nil {
		return core.Account{}, err
	}
	return s.ownAccounts.ChangePassword(ctx, current, s.sessions.Token(ctx), hash, request.UnlinkMediaServerIDs, s.clockNow())
}

// proveCurrentPassword checks the Bloom password of the signed-in account and
// returns the account as it is afterwards.
func (s *Server) proveCurrentPassword(
	ctx context.Context, account core.Account, password string,
) (core.Account, error) {
	if _, err := s.identity.Authenticate(ctx, account.Username, password); err != nil {
		if errors.Is(err, core.ErrInvalidCredentials) {
			return core.Account{}, &core.InvalidArgumentError{Field: "current_password", Code: "incorrect", Message: "the current password is incorrect"}
		}
		return core.Account{}, err
	}
	// A successful check may have upgraded the stored hash, so read it again.
	// The generation must still be the one this session was accepted with.
	current, err := s.accounts.GetAccount(ctx, account.ID)
	if err != nil {
		return core.Account{}, err
	}
	if current.SessionGeneration != account.SessionGeneration || current.Disabled {
		return core.Account{}, core.ErrAccountChanged
	}
	return current, nil
}

// continueSession gives this browser a new session after all sessions ended.
func (s *Server) continueSession(w http.ResponseWriter, r *http.Request, account core.Account) {
	ctx := r.Context()
	media := core.MediaSession{
		MediaServerID: s.sessions.GetString(ctx, core.SessionMediaServerKey),
		MediaUserID:   s.sessions.GetString(ctx, core.SessionMediaUserKey),
		Epoch:         s.sessions.GetInt64(ctx, core.SessionMediaEpochKey),
	}
	authenticated := s.sessions.GetInt64(ctx, core.SessionAuthenticatedKey)
	if err := s.putAccountSession(r, account, media); err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	// A new token proves nothing, so the last proof of a credential stays as old
	// as it was.
	s.sessions.Put(ctx, core.SessionAuthenticatedKey, authenticated)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleOwnSessions(w http.ResponseWriter, r *http.Request) {
	account, _ := accountFrom(r.Context())
	sessions, err := s.ownSessions.ListAccountSessions(r.Context(), account, s.sessions.Token(r.Context()))
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	items := make([]ownSessionResponse, 0, len(sessions))
	for _, session := range sessions {
		item := ownSessionResponse{
			ID: session.ID, UserAgent: session.UserAgent, ExpiresAt: session.ExpiresAt, Current: session.Current,
		}
		if !session.StartedAt.IsZero() {
			item.StartedAt = &session.StartedAt
		}
		items = append(items, item)
	}
	writeJSON(w, r, s.logger, http.StatusOK, ownSessionsResponse{Items: items})
}

func (s *Server) handleEndOtherSessions(w http.ResponseWriter, r *http.Request) {
	account, _ := accountFrom(r.Context())
	updated, err := s.ownAccounts.EndSessions(r.Context(), s.sessionProof(r.Context(), account))
	s.auditAuthority(r, "account.sessions_end", accountResource(account.ID), "", err)
	if err != nil {
		s.writeAuthorityError(w, r, err)
		return
	}
	s.continueSession(w, r, updated)
}

func (s *Server) handleEndOwnSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := hex.DecodeString(id); err != nil || len(id) != ownSessionIDCharacters {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "id", Code: "invalid", Message: "must be a session id"}})
		return
	}
	account, _ := accountFrom(r.Context())
	err := s.ownSessions.EndAccountSession(r.Context(), account, id)
	s.auditAuthority(r, "account.session_end", accountResource(account.ID), "", err)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleLinkOwnMediaUser links a media user after its password proves that the
// signed-in person controls it. The link is a lasting way to sign in, so a
// session alone is not enough: the person proves the Bloom account as well.
func (s *Server) handleLinkOwnMediaUser(w http.ResponseWriter, r *http.Request) {
	serverID, ok := s.uuidPathValue(w, r, "media_server_id")
	if !ok {
		return
	}
	request, ok := decodeRequest[linkOwnMediaUserRequest](s, w, r)
	if !ok {
		return
	}
	credentials := loginRequest{Username: request.Username, Password: request.Password}
	if fields := validateMediaCredentials(credentials); len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	account, _ := accountFrom(r.Context())
	const action = "account_media_user.link"
	resource := "account:" + account.ID + "/media_server:" + serverID
	holder, ok := s.confirmHolder(w, r, account, request.CurrentPassword, action, resource)
	if !ok {
		return
	}
	attempt := s.mediaLoginAttempt(request.Username, clientIP(r, s.trustedProxyCIDRs))
	attempt.actor, attempt.action = account.ID, action
	user, err := s.verifyMediaUser(w, r, serverID, credentials, attempt)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.authOperationTimeout)
	defer cancel()
	err = s.mediaIdentity.Link(ctx, holder, user)
	s.auditAuthority(r, action, resource, "", err)
	if err != nil {
		s.writeMediaServerError(w, r, err)
		return
	}
	s.writeOwnAccount(w, r, account.ID)
}

// sessionProof is what this request knows about its session.
func (s *Server) sessionProof(ctx context.Context, account core.Account) core.SessionProof {
	return core.SessionProof{
		AccountID: account.ID, Generation: account.SessionGeneration, Token: s.sessions.Token(ctx),
	}
}

// confirmHolder requires the Bloom password, or a recent sign-in on an account
// that has none. It returns the session that the proof holds for, and writes the
// refusal.
func (s *Server) confirmHolder(
	w http.ResponseWriter, r *http.Request, account core.Account, password, action, resource string,
) (core.SessionProof, bool) {
	if account.PasswordHash == nil {
		authenticated := time.UnixMicro(s.sessions.GetInt64(r.Context(), core.SessionAuthenticatedKey))
		if s.clockNow().Sub(authenticated) <= recentSignIn {
			return s.sessionProof(r.Context(), account), true
		}
		s.auditAuthority(r, action, resource, "", core.ErrRecentSignInRequired)
		writeError(w, r, s.logger, core.ErrRecentSignInRequired)
		return core.SessionProof{}, false
	}
	if password == "" || len(password) > core.MaxPasswordBytes {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "current_password", Code: "required", Message: "your Bloom password is required"}})
		return core.SessionProof{}, false
	}
	if !s.allowPasswordCheck(w, r, account, action) {
		return core.SessionProof{}, false
	}
	defer s.releasePasswordVerification()
	current, err := s.proveCurrentPassword(r.Context(), account, password)
	if err != nil {
		s.auditAuthority(r, action, resource, "", err)
		s.writeAuthorityError(w, r, err)
		return core.SessionProof{}, false
	}
	return s.sessionProof(r.Context(), current), true
}

func (s *Server) handleUnlinkOwnMediaUser(w http.ResponseWriter, r *http.Request) {
	serverID, ok := s.uuidPathValue(w, r, "media_server_id")
	if !ok {
		return
	}
	account, _ := accountFrom(r.Context())
	ctx, cancel := context.WithTimeout(r.Context(), s.authOperationTimeout)
	defer cancel()
	err := s.ownAccounts.UnlinkMediaUser(ctx, s.sessionProof(ctx, account), serverID, s.clockNow())
	s.auditAuthority(r, "account_media_user.unlink", "account:"+account.ID+"/media_server:"+serverID, "", err)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
