package http

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type accountResponse struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	request, ok := s.decodeLogin(w, r)
	if !ok {
		return
	}
	ip := clientIP(r, s.trustedProxyCIDRs)
	attempt := s.localLoginAttempt(request.Username, ip)
	if !s.acquirePasswordVerification() {
		s.writeAuthenticationBusy(w, r, attempt)
		return
	}
	allowed, retry := s.loginLimiter.allow("ip:"+ip, "username:"+request.Username)
	if !allowed {
		s.releasePasswordVerification()
		s.writeRateLimited(w, r, attempt, retry)
		return
	}
	var cancel context.CancelFunc
	r, cancel = s.withAuthenticationDeadline(r)
	defer cancel()
	account, err := s.verifyCredentials(r.Context(), request.Username, request.Password)
	if err != nil {
		s.writeLoginFailure(w, r, attempt, err)
		return
	}
	s.completeLogin(w, r, account, attempt)
}

// loginAttempt identifies one sign-in attempt in metrics and audit events. The
// subject is a keyed digest: the submitted username is never recorded.
type loginAttempt struct {
	provider  telemetry.AuditProvider
	subjectID string
	ip        string
	// actor and action are empty for a sign-in and name the account and the
	// change when a signed-in person confirms a password.
	actor, action string
	// media is the media identity that signed in, if any.
	media core.MediaSession
}

func (s *Server) localLoginAttempt(username, ip string) loginAttempt {
	return loginAttempt{provider: telemetry.AuditProviderLocal, subjectID: s.usernameSubjectID(username), ip: ip}
}

func (s *Server) countLogin(attempt loginAttempt, outcome string) {
	s.metrics.IncLoginAttempt(string(attempt.provider), outcome)
}

func (s *Server) completeLogin(
	w http.ResponseWriter,
	r *http.Request,
	account core.Account,
	attempt loginAttempt,
) {
	if err := s.revokeInboundSession(r.Context()); err != nil {
		s.writeLoginInternalError(w, r, attempt, err)
		return
	}
	snapshot, err := s.loadAuthorizationSnapshot(r.Context(), account.ID)
	if err != nil {
		s.writeLoginInternalError(w, r, attempt, err)
		return
	}
	if err := s.createAuthenticatedSession(r, account, attempt.media); err != nil {
		s.writeLoginInternalError(w, r, attempt, err)
		return
	}
	s.setLoginCommitTelemetry(sessionState(r.Context()), r, account.ID, attempt)
	writeJSON(w, r, s.logger, http.StatusOK, currentAccountDTO(account, snapshot))
}

func (s *Server) revokeInboundSession(ctx context.Context) error {
	state := sessionState(ctx)
	if state == nil || !state.inbound {
		return nil
	}
	state.clearCookie = true
	if !state.resolved {
		return nil
	}
	if err := s.sessions.Destroy(ctx); err != nil {
		return fmt.Errorf("destroy inbound session: %w", err)
	}
	return nil
}

func (s *Server) createAuthenticatedSession(
	r *http.Request, account core.Account, media core.MediaSession,
) error {
	if err := s.putAccountSession(r, account, media); err != nil {
		return err
	}
	sessionState(r.Context()).replacementReady = true
	return nil
}

func (s *Server) setLoginCommitTelemetry(
	state *sessionRequestState, r *http.Request, accountID string, attempt loginAttempt,
) {
	state.afterCommit = func() {
		s.countLogin(attempt, "success")
		s.emitLoginAudit(r, accountID, "", accountResource(accountID), telemetry.AuditSuccess, "authenticated", attempt)
	}
	state.onCommitFailed = func(error) {
		s.countLogin(attempt, "internal_error")
		s.emitLoginAudit(r, accountID, "", accountResource(accountID), telemetry.AuditFailure, "internal_error", attempt)
	}
}

func (s *Server) acquirePasswordVerification() bool {
	select {
	case s.passwordVerifications <- struct{}{}:
		return true
	default:
		return false
	}
}

func (s *Server) releasePasswordVerification() { <-s.passwordVerifications }

func (s *Server) verifyCredentials(ctx context.Context, username, password string) (core.Account, error) {
	account, err := s.authenticateWithSlot(ctx, username, password)
	if err != nil {
		return core.Account{}, err
	}
	if err := ctx.Err(); err != nil {
		return core.Account{}, fmt.Errorf("authentication deadline: %w", err)
	}
	return account, nil
}

func (s *Server) authenticateWithSlot(ctx context.Context, username, password string) (core.Account, error) {
	defer s.releasePasswordVerification()
	return s.identity.Authenticate(ctx, username, password)
}

func (s *Server) withAuthenticationDeadline(r *http.Request) (*http.Request, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(r.Context(), s.authOperationTimeout)
	state := sessionState(ctx)
	state.authDeadline, _ = ctx.Deadline()
	return r.WithContext(ctx), cancel
}

func (s *Server) decodeLogin(w http.ResponseWriter, r *http.Request) (loginRequest, bool) {
	if !loginContentTypeSupported(r.Header.Get("Content-Type")) {
		writeError(w, r, s.logger, errUnsupportedMediaType)
		return loginRequest{}, false
	}
	request, err := httputil.DecodeJSON[loginRequest](w, r, s.maxBodyBytes)
	if err != nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "body", Code: "invalid", Message: "must be one valid JSON object"}})
		return loginRequest{}, false
	}
	fields := make([]httputil.FieldError, 0, 2)
	if request.Username == "" {
		fields = append(fields, httputil.FieldError{Field: "username", Code: "required", Message: "username is required"})
	} else if utf8.RuneCountInString(request.Username) > core.MaxSubmittedUsernameCharacters {
		fields = append(fields, httputil.FieldError{Field: "username", Code: "too_long", Message: "username is too long"})
	} else if key, usernameErr := core.UsernameKey(request.Username); usernameErr != nil {
		fields = append(fields, httputil.FieldError{Field: "username", Code: "invalid", Message: "username is invalid"})
	} else {
		request.Username = key
	}
	if request.Password == "" {
		fields = append(fields, httputil.FieldError{Field: "password", Code: "required", Message: "password is required"})
	} else if len(request.Password) > core.MaxPasswordBytes || utf8.RuneCountInString(request.Password) > core.MaxPasswordCharacters {
		fields = append(fields, httputil.FieldError{Field: "password", Code: "too_long", Message: "password is too long"})
	}
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return loginRequest{}, false
	}
	return request, true
}

var errUnsupportedMediaType = errors.New("content type must be application/json")

func loginContentTypeSupported(value string) bool {
	mediaType, _, err := mime.ParseMediaType(value)
	return err == nil && strings.EqualFold(mediaType, "application/json")
}

func (s *Server) writeValidation(w http.ResponseWriter, r *http.Request, fields []httputil.FieldError) {
	writeJSON(w, r, s.logger, http.StatusUnprocessableEntity, httputil.ErrorResponse{
		Code: codeValidationFailed, Message: "request validation failed",
		Fields: fields, RequestID: requestIDFrom(r.Context()),
	})
}

func (s *Server) writeLoginFailure(w http.ResponseWriter, r *http.Request, attempt loginAttempt, err error) {
	var failure *core.CredentialFailure
	if !errors.As(err, &failure) {
		s.writeLoginInternalError(w, r, attempt, err)
		return
	}
	reason := string(failure.Reason)
	s.countLogin(attempt, reason)
	s.emitFailedLoginAudit(r, reason, attempt)
	writeError(w, r, s.logger, core.ErrInvalidCredentials)
}

func (s *Server) writeLoginInternalError(w http.ResponseWriter, r *http.Request, attempt loginAttempt, err error) {
	s.countLogin(attempt, "internal_error")
	s.emitFailedLoginAudit(r, "internal_error", attempt)
	writeError(w, r, s.logger, err)
}

func (s *Server) writeRateLimited(w http.ResponseWriter, r *http.Request, attempt loginAttempt, retry time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(retry)))
	s.countLogin(attempt, "rate_limited")
	s.emitFailedLoginAudit(r, "rate_limited", attempt)
	writeError(w, r, s.logger, errRateLimited)
}

func (s *Server) writeAuthenticationBusy(w http.ResponseWriter, r *http.Request, attempt loginAttempt) {
	w.Header().Set("Retry-After", "1")
	s.countLogin(attempt, "overloaded")
	s.emitFailedLoginAudit(r, "overloaded", attempt)
	writeError(w, r, s.logger, errAuthenticationBusy)
}

func (s *Server) emitAuthAudit(
	r *http.Request,
	actor, action, resource string,
	result telemetry.AuditResult,
	reason, ip string,
) {
	err := s.audit.Emit(r.Context(), telemetry.AuditEvent{
		Actor: actor, Action: action, Resource: resource, Result: result,
		Reason: reason, Source: ip, RequestID: requestIDFrom(r.Context()),
	})
	if err == nil {
		return
	}
	s.auditFailureMetrics.IncAuditWriteFailure()
	s.logger.ErrorContext(r.Context(), "write audit event", "error", err, "action", action)
}

func (s *Server) emitFailedLoginAudit(r *http.Request, reason string, attempt loginAttempt) {
	actor := attempt.actor
	if actor == "" {
		actor = "anonymous"
	}
	s.emitLoginAudit(r, actor, attempt.subjectID, routeResource(r), telemetry.AuditFailure, reason, attempt)
}

func (s *Server) emitLoginAudit(
	r *http.Request,
	actor, subjectID, resource string,
	result telemetry.AuditResult,
	reason string,
	attempt loginAttempt,
) {
	action := attempt.action
	if action == "" {
		action = "auth.login"
	}
	err := s.audit.Emit(r.Context(), telemetry.AuditEvent{
		Actor: actor, SubjectID: subjectID, Action: action, Resource: resource, Result: result,
		Reason: reason, Source: attempt.ip, Provider: attempt.provider, RequestID: requestIDFrom(r.Context()),
	})
	if err == nil {
		return
	}
	s.auditFailureMetrics.IncAuditWriteFailure()
	s.logger.ErrorContext(r.Context(), "write audit event", "error", err, "action", action)
}

const (
	auditResourceRouteUnmatched   = "route:unmatched"
	auditResourceAuthLogin        = "route:auth.login"
	auditResourceAuthLogout       = "route:auth.logout"
	auditResourceAuthMediaLogin   = "route:auth.media_server.login"
	auditResourceAuthMe           = "route:auth.me"
	auditResourceAuthPermissions  = "route:auth.permissions"
	auditResourceAuthProviders    = "route:auth.providers"
	auditResourceAuthOIDCStart    = "route:auth.oidc.start"
	auditResourceAuthOIDCCallback = "route:auth.oidc.callback"
	auditResourceRoles            = "route:roles"
	auditResourceOwnAccount       = "route:me"
	auditResourceAccounts         = "route:accounts"
	auditResourceMediaServers     = "route:media_servers"
	auditResourceDownloadManagers = "route:download_managers"
	auditResourceModules          = "route:modules"
	auditResourceDownloadClients  = "route:download_clients"
	auditResourceDownloads        = "route:downloads"
	auditResourceIndexerSites     = "route:indexer_sites"
	auditResourceIndexerHelper    = "route:indexer_helper"
	auditResourceDefinitions      = "route:definitions"
	auditResourceReleaseSearches  = "route:release_searches"
	auditResourceNotifications    = "route:notification_channels"
	auditResourceInvites          = "route:invites"
	auditResourceInvitePublic     = "route:invite_public"
	auditResourcePlayback         = "route:playback"
	auditResourceActivity         = "route:activity"
	auditResourceExclusions       = "route:exclusions"
	auditResourceImports          = "route:imports"
	auditResourceWatchExports     = "route:watch_exports"
	auditResourceBackup           = "route:backup"
	auditResourceStats            = "route:stats"
	auditResourceMetadata         = "route:metadata"
	auditResourceMetadataSettings = "route:metadata.settings"
	auditResourceRequestProfiles  = "route:request_profiles"
	auditResourceRequests         = "route:requests"
	auditResourceRequestQuotas    = "route:request_quotas"
	auditResourcePeople           = "route:people"
)

func routeResource(r *http.Request) string {
	if resource := maintenanceRouteResource(r.Pattern); resource != "" {
		return resource
	}
	switch r.Pattern {
	case "/api/v1/auth/login":
		return auditResourceAuthLogin
	case "/api/v1/auth/media-servers/{id}/login":
		return auditResourceAuthMediaLogin
	case "/api/v1/auth/logout":
		return auditResourceAuthLogout
	case "/api/v1/auth/me":
		return auditResourceAuthMe
	case "/api/v1/auth/permissions":
		return auditResourceAuthPermissions
	case "/api/v1/auth/providers":
		return auditResourceAuthProviders
	case "/api/v1/auth/oidc/start":
		return auditResourceAuthOIDCStart
	case "/api/v1/auth/oidc/callback":
		return auditResourceAuthOIDCCallback
	case "/api/v1/roles", "/api/v1/roles/{id}":
		return auditResourceRoles
	case "/api/v1/accounts", "/api/v1/accounts/{id}", "/api/v1/accounts/{id}/roles/{role_id}",
		"/api/v1/accounts/{id}/api-keys", "/api/v1/accounts/{id}/api-keys/{key_id}":
		return auditResourceAccounts
	case "/api/v1/me/account", "/api/v1/me/password", "/api/v1/me/sessions", "/api/v1/me/sessions/{id}",
		"/api/v1/me/media-users/{media_server_id}", "/api/v1/me/api-keys", "/api/v1/me/api-keys/{id}":
		return auditResourceOwnAccount
	case "/api/v1/media-servers", "/api/v1/media-servers/{id}",
		"/api/v1/media-servers/{id}/probe", "/api/v1/media-servers/{id}/libraries",
		"/api/v1/media-servers/{id}/users", "/api/v1/media-servers/{id}/sign-in",
		"/api/v1/media-servers/{id}/items/{item_id}/image":
		return auditResourceMediaServers
	case "/api/v1/download-managers", "/api/v1/download-managers/{id}", "/api/v1/download-managers/{id}/options":
		return auditResourceDownloadManagers
	case "/api/v1/notification-channels", "/api/v1/notification-channels/{id}",
		"/api/v1/notification-channels/{id}/test", "/api/v1/notification-channels/{id}/deliveries",
		"/api/v1/me/notification-preferences":
		return auditResourceNotifications
	case "/api/v1/invites", "/api/v1/invites/{id}", "/api/v1/invites/servers",
		"/api/v1/invites/provisioning-failures", "/api/v1/invites/provisioning-failures/{id}":
		return auditResourceInvites
	case "/api/v1/invite/{code}", "/api/v1/invite/{code}/accept":
		return auditResourceInvitePublic
	case "/api/v1/playback/now", "/api/v1/playback/history", "/api/v1/playback/watches/{id}",
		"/api/v1/playback/watches/{id}/positions":
		return auditResourcePlayback
	case "/api/v1/activity", "/api/v1/media-servers/{id}/users/{media_user_id}/timeline":
		return auditResourceActivity
	case "/api/v1/media-servers/{id}/exclusions":
		return auditResourceExclusions
	case "/api/v1/stats/overview", "/api/v1/stats/daily", "/api/v1/stats/patterns",
		"/api/v1/stats/titles", "/api/v1/stats/users", "/api/v1/stats/libraries",
		"/api/v1/stats/users/{media_server_id}/{media_user_id}", "/api/v1/stats/me",
		"/api/v1/me/media-users":
		return auditResourceStats
	case "/api/v1/accounts/{id}/media-users", "/api/v1/accounts/{id}/media-users/{media_server_id}":
		return auditResourceMediaServers
	case "/api/v1/metadata/search", "/api/v1/metadata/movies/{id}", "/api/v1/metadata/series/{id}",
		"/api/v1/metadata/movies/{id}/ratings", "/api/v1/metadata/series/{id}/ratings":
		return auditResourceMetadata
	case "/api/v1/metadata/providers/tmdb/key", "/api/v1/metadata/providers/omdb/key":
		return auditResourceMetadataSettings
	case "/api/v1/request-profiles", "/api/v1/request-profiles/{id}":
		return auditResourceRequestProfiles
	case "/api/v1/requests", "/api/v1/requests/{id}", "/api/v1/requests/{id}/progress",
		"/api/v1/requests/{id}/approve", "/api/v1/requests/{id}/decline",
		"/api/v1/titles/{provider}/{provider_id}/subscription":
		return auditResourceRequests
	case "/api/v1/roles/{id}/request-quota", "/api/v1/accounts/{id}/request-quota":
		return auditResourceRequestQuotas
	default:
		if usesMetadataDiscovery(r.Pattern) {
			return auditResourceMetadata
		}
		return auditResourceRouteUnmatched
	}
}

// maintenanceRouteResource names the routes for imports, exports, backups, modules,
// indexers, and download clients.
func maintenanceRouteResource(pattern string) string {
	switch pattern {
	case "/api/v1/modules", "/api/v1/modules/{name}":
		return auditResourceModules
	case "/api/v1/indexers/sites", "/api/v1/indexers/sites/{id}", "/api/v1/indexers/sites/{id}/test",
		"/api/v1/indexers/sites/{id}/enabled", "/api/v1/indexers/sites/{id}/form", "/api/v1/indexers/sites/{id}/definition/retry":
		return auditResourceIndexerSites
	case downloadClientsRoute, downloadClientsRoute + "/check", downloadClientsRoute + "/{id}", downloadClientsRoute + "/{id}/test":
		return auditResourceDownloadClients
	case downloadTargetsRoute, downloadsRoute, downloadsRoute + "/{id}", downloadsRoute + "/{id}/send-again", downloadsRoute + "/{id}/give-up":
		return auditResourceDownloads
	case "/api/v1/indexers/definitions", "/api/v1/indexers/definitions/source", "/api/v1/indexers/definitions/set",
		"/api/v1/indexers/definitions/retry", "/api/v1/indexers/definitions/before", "/api/v1/indexers/definitions/sites", "/api/v1/indexers/definitions/sites/{id}":
		return auditResourceDefinitions
	case indexerHelperRoute:
		return auditResourceIndexerHelper
	case "/api/v1/indexers/searches", "/api/v1/indexers/searches/{id}", "/api/v1/indexers/searches/{id}/results", "/api/v1/indexers/releases/{id}/file":
		return auditResourceReleaseSearches
	case "/api/v1/imports", "/api/v1/imports/{id}", "/api/v1/imports/{id}/cancel":
		return auditResourceImports
	case "/api/v1/exports/watches":
		return auditResourceWatchExports
	case "/api/v1/backup", "/api/v1/backup/schedule", "/api/v1/backup/schedule/confirm-directory":
		return auditResourceBackup
	default:
		return ""
	}
}

const usernameAuditKeyContext = "bloom/audit/username-correlation/v1"

func deriveUsernameAuditKey(master []byte) [sha256.Size]byte {
	mac := hmac.New(sha256.New, master)
	if _, err := mac.Write([]byte(usernameAuditKeyContext)); err != nil {
		panic("sha256 HMAC rejected a write")
	}
	var key [sha256.Size]byte
	copy(key[:], mac.Sum(nil))
	return key
}

const usernameAuditIDBytes = 16

func (s *Server) usernameSubjectID(username string) string {
	key, err := core.UsernameKey(username)
	if err != nil {
		key = "invalid"
	}
	return s.subjectDigest(key)
}

func (s *Server) subjectDigest(key string) string {
	mac := hmac.New(sha256.New, s.usernameAuditKey[:])
	if _, err := mac.Write([]byte(key)); err != nil {
		panic("sha256 HMAC rejected a write")
	}
	return "username:" + hex.EncodeToString(mac.Sum(nil)[:usernameAuditIDBytes])
}

func accountResource(accountID string) string { return "account:" + accountID }

func accountDTO(account core.Account) accountResponse {
	return accountResponse{ID: account.ID, Username: account.Username}
}

func clientIP(r *http.Request, trusted []netip.Prefix) string {
	peer, err := parseRemoteAddress(r.RemoteAddr)
	if err != nil {
		return "unknown"
	}
	if !addressTrusted(peer, trusted) {
		return peer.String()
	}
	forwarded, ok := forwardedHops(r.Header)
	if !ok {
		return peer.String()
	}
	for _, value := range slices.Backward(forwarded) {
		candidate, err := netip.ParseAddr(value)
		if err != nil {
			return peer.String()
		}
		candidate = candidate.Unmap()
		if !addressTrusted(candidate, trusted) {
			return candidate.String()
		}
	}
	return peer.String()
}

const maxForwardedHops = 64

func forwardedHops(header http.Header) ([]string, bool) {
	hops := make([]string, 0, 4)
	for _, field := range header.Values("X-Forwarded-For") {
		for value := range strings.SplitSeq(field, ",") {
			if len(hops) == maxForwardedHops {
				return nil, false
			}
			hops = append(hops, strings.TrimSpace(value))
		}
	}
	return hops, true
}

func parseRemoteAddress(remote string) (netip.Addr, error) {
	if addrPort, err := netip.ParseAddrPort(remote); err == nil {
		return addrPort.Addr().Unmap(), nil
	}
	addr, err := netip.ParseAddr(remote)
	if err != nil {
		return netip.Addr{}, err
	}
	return addr.Unmap(), nil
}

func addressTrusted(addr netip.Addr, trusted []netip.Prefix) bool {
	for _, prefix := range trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}
