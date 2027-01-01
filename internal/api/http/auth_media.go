package http

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"unicode/utf8"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// mediaIdentity is the media-server sign-in seam. Verify calls the media
// server; SignIn and Link only touch Bloom's database.
type mediaIdentity interface {
	Verify(ctx context.Context, mediaServerID, username, password string) (core.VerifiedMediaUser, error)
	SignIn(ctx context.Context, user core.VerifiedMediaUser) (core.MediaUserSignInResult, error)
	Link(ctx context.Context, holder core.SessionProof, user core.VerifiedMediaUser) error
}

type mediaServerSignInRequest struct {
	Enabled        *bool  `json:"enabled"`
	MatchUsernames *bool  `json:"match_usernames"`
	DefaultRoleID  string `json:"default_role_id"`
}

type signInRoleResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Administrative warns that the role can manage Bloom itself.
	Administrative bool `json:"administrative"`
}

type mediaServerSignInResponse struct {
	Enabled        bool   `json:"enabled"`
	DefaultRoleID  string `json:"default_role_id"`
	DefaultRole    string `json:"default_role"`
	MatchUsernames bool   `json:"match_usernames"`
	// AvailableRoles lists the roles the caller may choose as the default.
	AvailableRoles []signInRoleResponse `json:"available_roles"`
}

// mediaSignInProviders lists servers that offer sign-in. A storage failure
// hides them and leaves the other methods usable.
func (s *Server) mediaSignInProviders(ctx context.Context) []authProvider {
	if s.mediaSignIn == nil || s.mediaIdentity == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, maxAuthOperationTimeout)
	defer cancel()
	servers, err := s.mediaSignIn.ListMediaServerSignIns(ctx)
	if err != nil {
		s.logger.WarnContext(ctx, "list media-server sign-in methods failed", "error", err)
		return nil
	}
	providers := make([]authProvider, 0, len(servers))
	for _, server := range servers {
		providers = append(providers, authProvider{ID: "media_server", DisplayName: server.Name, MediaServerID: server.ID})
	}
	return providers
}

func (s *Server) handleMediaServerLogin(w http.ResponseWriter, r *http.Request) {
	serverID, ok := s.mediaServerID(w, r)
	if !ok {
		return
	}
	request, ok := s.decodeMediaCredentials(w, r)
	if !ok {
		return
	}
	attempt := s.mediaLoginAttempt(request.Username, clientIP(r, s.trustedProxyCIDRs))
	user, err := s.verifyMediaUser(w, r, serverID, request, attempt)
	if err != nil {
		return
	}
	r, cancel := s.withAuthenticationDeadline(r)
	defer cancel()
	result, err := s.mediaIdentity.SignIn(r.Context(), user)
	if err != nil {
		s.writeMediaLoginFailure(w, r, attempt, err)
		return
	}
	if result.Provisioned {
		s.auditMediaProvisioning(r, result)
	}
	attempt.media = core.MediaSession{
		AccountID: result.Account.ID, MediaServerID: serverID, MediaUserID: user.User.ID,
		Epoch: result.Epoch,
	}
	if s.mediaSessions != nil {
		s.mediaSessions.Confirm(serverID, user.User.ID)
	}
	s.completeLogin(w, r, result.Account, attempt)
}

func (s *Server) mediaLoginAttempt(username, ip string) loginAttempt {
	subjectID := s.subjectDigest("media:" + core.MediaServerNameKey(username))
	if key, err := core.UsernameKey(username); err == nil {
		subjectID = s.subjectDigest(key)
	}
	return loginAttempt{provider: telemetry.AuditProviderMediaServer, subjectID: subjectID, ip: ip}
}

// mediaSessionGuard ends sessions whose media identity may no longer sign in.
type mediaSessionGuard interface {
	Check(ctx context.Context, session core.MediaSession) error
	Confirm(mediaServerID, mediaUserID string)
}

// verifyMediaUser applies the sign-in limits and asks the media server. It has
// its own concurrency slots, so a slow media server cannot block local sign-in.
// It writes the response when it returns an error.
func (s *Server) verifyMediaUser(
	w http.ResponseWriter, r *http.Request, serverID string, request loginRequest, attempt loginAttempt,
) (core.VerifiedMediaUser, error) {
	select {
	case s.mediaSignIns <- struct{}{}:
	default:
		s.writeAuthenticationBusy(w, r, attempt)
		return core.VerifiedMediaUser{}, errAuthenticationBusy
	}
	defer func() { <-s.mediaSignIns }()
	key := "media:" + serverID + ":" + core.MediaServerNameKey(request.Username)
	if allowed, retry := s.loginLimiter.allow("ip:"+attempt.ip, key); !allowed {
		s.writeRateLimited(w, r, attempt, retry)
		return core.VerifiedMediaUser{}, errRateLimited
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.mediaOperationTimeout)
	defer cancel()
	user, err := s.mediaIdentity.Verify(ctx, serverID, request.Username, request.Password)
	if err != nil {
		s.writeMediaLoginFailure(w, r, attempt, err)
		return core.VerifiedMediaUser{}, err
	}
	return user, nil
}

// writeMediaLoginFailure keeps "wrong password" apart from "no answer": a media
// server that is down must not look like a rejected credential.
func (s *Server) writeMediaLoginFailure(w http.ResponseWriter, r *http.Request, attempt loginAttempt, err error) {
	if errors.Is(err, core.ErrInvalidCredentials) {
		s.writeLoginFailure(w, r, attempt, err)
		return
	}
	reason := "internal_error"
	switch {
	case isMediaServerError(err):
		reason = "provider_unavailable"
	case errors.Is(err, core.ErrNotFound):
		reason = "provider_disabled"
	case errors.Is(err, core.ErrMediaSignInChanged):
		reason = "overloaded"
		w.Header().Set("Retry-After", "1")
	default:
		if _, code, ok := authorityErrorClass(err); ok {
			reason = code
		}
	}
	s.countLogin(attempt, reason)
	s.emitFailedLoginAudit(r, reason, attempt)
	s.writeMediaServerError(w, r, err)
}

func (s *Server) auditMediaProvisioning(r *http.Request, result core.MediaUserSignInResult) {
	ip := clientIP(r, s.trustedProxyCIDRs)
	s.emitAuthAudit(r, result.Account.ID, "account.create", accountResource(result.Account.ID),
		telemetry.AuditSuccess, "media_server_sign_in", ip)
	event := telemetry.RoleAssignmentAuditEvent(
		result.Account.ID, result.Account.ID, result.Role, telemetry.AuditSuccess, "media_server_default", ip)
	event.Provider, event.RequestID = telemetry.AuditProviderMediaServer, requestIDFrom(r.Context())
	s.emitAudit(r, event)
}

func (s *Server) emitAudit(r *http.Request, event telemetry.AuditEvent) {
	if err := s.audit.Emit(r.Context(), event); err != nil {
		s.auditFailureMetrics.IncAuditWriteFailure()
		s.logger.ErrorContext(r.Context(), "write audit event", "error", err, "action", event.Action)
	}
}

// decodeMediaCredentials keeps the username as typed. A media server allows
// names, such as one with spaces, that Bloom's username rules refuse.
func (s *Server) decodeMediaCredentials(w http.ResponseWriter, r *http.Request) (loginRequest, bool) {
	request, ok := decodeRequest[loginRequest](s, w, r)
	if !ok {
		return loginRequest{}, false
	}
	if fields := validateMediaCredentials(request); len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return loginRequest{}, false
	}
	return request, true
}

func validateMediaCredentials(request loginRequest) []httputil.FieldError {
	fields := make([]httputil.FieldError, 0, 2)
	if !core.ValidMediaUsername(request.Username) {
		fields = append(fields, httputil.FieldError{Field: "username", Code: "invalid", Message: "must be 1 to 64 bytes without control characters"})
	}
	if request.Password == "" {
		fields = append(fields, httputil.FieldError{Field: "password", Code: "required", Message: "password is required"})
	} else if len(request.Password) > core.MaxPasswordBytes || utf8.RuneCountInString(request.Password) > core.MaxPasswordCharacters {
		fields = append(fields, httputil.FieldError{Field: "password", Code: "too_long", Message: "password is too long"})
	}
	return fields
}

// decodeRequest decodes one JSON body or writes the client error.
func decodeRequest[T any](s *Server, w http.ResponseWriter, r *http.Request) (T, bool) {
	var zero T
	if !loginContentTypeSupported(r.Header.Get("Content-Type")) {
		writeError(w, r, s.logger, errUnsupportedMediaType)
		return zero, false
	}
	request, err := httputil.DecodeJSON[T](w, r, s.maxBodyBytes)
	if err != nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "body", Code: "invalid", Message: "must be one valid JSON object"}})
		return zero, false
	}
	return request, true
}

func (s *Server) handleGetMediaServerSignIn(w http.ResponseWriter, r *http.Request) {
	id, ok := s.mediaServerID(w, r)
	if !ok {
		return
	}
	settings, err := s.mediaSignIn.GetMediaServerSignIn(r.Context(), id)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	s.writeMediaServerSignIn(w, r, settings)
}

func (s *Server) handleSetMediaServerSignIn(w http.ResponseWriter, r *http.Request) {
	id, ok := s.mediaServerID(w, r)
	if !ok {
		return
	}
	request, ok := decodeRequest[mediaServerSignInRequest](s, w, r)
	if !ok {
		return
	}
	if fields := request.validate(); len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	account, _ := accountFrom(r.Context())
	settings, err := s.mediaSignIn.SetMediaServerSignIn(r.Context(), account.ID, core.MediaServerSignInChange{
		MediaServerID: id, Enabled: *request.Enabled, DefaultRoleID: request.DefaultRoleID,
		MatchUsernames: *request.MatchUsernames, Now: s.clockNow(),
	})
	event := telemetry.AuditEvent{
		Actor: account.ID, Action: "media_server.sign_in.set", Resource: mediaServerResource(id),
		Result: telemetry.AuditSuccess, Reason: "disabled",
		Source: clientIP(r, s.trustedProxyCIDRs), RequestID: requestIDFrom(r.Context()),
	}
	if err != nil {
		event.Result, event.Reason = telemetry.AuditFailure, authorityFailureReason(err)
		s.emitAudit(r, event)
		s.writeAuthorityError(w, r, err)
		return
	}
	event.Role = settings.DefaultRole
	if settings.Enabled {
		event.Reason = "enabled"
	}
	s.emitAudit(r, event)
	s.writeMediaServerSignIn(w, r, settings)
}

func (request mediaServerSignInRequest) validate() []httputil.FieldError {
	fields := make([]httputil.FieldError, 0, 2)
	if request.Enabled == nil {
		fields = append(fields, httputil.FieldError{Field: "enabled", Code: "required", Message: "must be true or false"})
	}
	if request.MatchUsernames == nil {
		fields = append(fields, httputil.FieldError{Field: "match_usernames", Code: "required", Message: "must be true or false"})
	}
	if request.DefaultRoleID != "" && !core.ValidID(request.DefaultRoleID) {
		fields = append(fields, httputil.FieldError{Field: "default_role_id", Code: "invalid", Message: "must be a valid UUID or empty"})
	}
	return fields
}

// writeAuthorityError turns a field-level rule failure into a validation
// response and every other failure into its documented code.
func (s *Server) writeAuthorityError(w http.ResponseWriter, r *http.Request, err error) {
	if invalid, ok := errors.AsType[*core.InvalidArgumentError](err); ok {
		s.writeValidation(w, r, []httputil.FieldError{{Field: invalid.Field, Code: invalid.Code, Message: invalid.Message}})
		return
	}
	writeError(w, r, s.logger, err)
}

func (s *Server) writeMediaServerSignIn(w http.ResponseWriter, r *http.Request, settings core.MediaServerSignIn) {
	roles, err := s.roles.ListRoles(r.Context(), "", core.MaxRoles)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	permissions, _ := permissionsFrom(r.Context())
	actor := core.Authority{Permissions: permissions}
	available := make([]signInRoleResponse, 0, len(roles))
	for _, role := range roles {
		if core.AuthorizeGrant(actor, role.Permissions) == nil {
			available = append(available, signInRoleResponse{ID: role.ID, Name: role.Name, Administrative: administrativeRole(role)})
		}
	}
	writeJSON(w, r, s.logger, http.StatusOK, mediaServerSignInResponse{
		Enabled: settings.Enabled, DefaultRoleID: settings.DefaultRoleID, DefaultRole: settings.DefaultRole,
		MatchUsernames: settings.MatchUsernames,
		AvailableRoles: available,
	})
}

func administrativeRole(role core.Role) bool {
	return slices.ContainsFunc(role.Permissions, func(permission core.Permission) bool {
		return permission.Module() == "admin" || permission == core.PermissionUsersManage
	})
}

// authorityRouteAvailable reports whether the optional dependencies of an
// account, role, or media sign-in route are wired.
func (s *Server) authorityRouteAvailable(route apiRoute) bool {
	switch route.path {
	case "/api/v1/auth/media-servers/{id}/login":
		return s.mediaIdentity != nil
	case "/api/v1/media-servers/{id}/sign-in":
		return s.mediaSignIn != nil && s.roles != nil
	case "/api/v1/media-servers/{id}/signup-help":
		return s.signupHelp != nil
	case "/api/v1/me/signup-help":
		return s.signupHelp != nil && s.accountMediaUsers != nil
	case "/api/v1/roles/{id}":
		return s.roleManager != nil
	case "/api/v1/accounts/{id}/roles/{role_id}":
		return s.accountRoles != nil
	case "/api/v1/me/account":
		return s.accountAdmin != nil
	case "/api/v1/me/password":
		return s.ownAccounts != nil
	case "/api/v1/me/sessions", "/api/v1/me/sessions/{id}":
		return s.ownAccounts != nil && s.ownSessions != nil
	case "/api/v1/me/media-users/{media_server_id}":
		return s.mediaIdentity != nil && s.ownAccounts != nil
	case "/api/v1/me/api-keys", "/api/v1/me/api-keys/{id}", "/api/v1/accounts/{id}/api-keys", "/api/v1/accounts/{id}/api-keys/{key_id}":
		return s.apiKeys != nil
	default:
		return s.authorityWriteAvailable(route)
	}
}

// boundedAuthorityRoute reports whether the route waits only on the database,
// where a change may queue behind another one, and so needs a deadline.
func boundedAuthorityRoute(route apiRoute) bool {
	switch route.path {
	case "/api/v1/roles", "/api/v1/roles/{id}", "/api/v1/accounts/{id}/roles/{role_id}",
		"/api/v1/me/account", "/api/v1/me/password", "/api/v1/me/sessions", "/api/v1/me/sessions/{id}",
		"/api/v1/me/signup-help", "/api/v1/me/api-keys", "/api/v1/me/api-keys/{id}",
		"/api/v1/accounts/{id}/api-keys", "/api/v1/accounts/{id}/api-keys/{key_id}":
		return true
	case "/api/v1/accounts", "/api/v1/accounts/{id}":
		return route.method != http.MethodGet
	default:
		return false
	}
}

// authorityWriteAvailable covers writes that share a path with a read.
func (s *Server) authorityWriteAvailable(route apiRoute) bool {
	if route.method == http.MethodGet {
		return true
	}
	switch route.path {
	case "/api/v1/roles":
		return s.roleManager != nil
	case "/api/v1/accounts", "/api/v1/accounts/{id}":
		return s.accountManager != nil && s.accountAdmin != nil
	default:
		return true
	}
}
