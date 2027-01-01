package http

import (
	"context"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// apiKeyLifetimes are the ends that a key can have. Zero is none.
var apiKeyLifetimes = map[string]struct{ years, days int }{
	"30d": {days: 30}, "90d": {days: 90}, "1y": {years: 1}, "never": {},
}

const defaultAPIKeyLifetime = "1y"

type createAPIKeyRequest struct {
	Name     string `json:"name"`
	Lifetime string `json:"lifetime"`
}

type apiKeyResponse struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at"`
	Expired   bool       `json:"expired"`
}

type createdAPIKeyResponse struct {
	// Key is the key itself. No later answer has it.
	Key    string         `json:"key"`
	APIKey apiKeyResponse `json:"api_key"`
}

type apiKeysResponse struct {
	Items []apiKeyResponse `json:"items"`
}

func (s *Server) handleCreateOwnAPIKey(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[createAPIKeyRequest](s, w, r)
	if !ok {
		return
	}
	if request.Lifetime == "" {
		request.Lifetime = defaultAPIKeyLifetime
	}
	if fields := request.problems(); len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	account, _ := accountFrom(r.Context())
	key, err := newAPIKey(account.ID, request, s.clockNow())
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	secret, hash, err := core.NewAPIKeySecret()
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.authOperationTimeout)
	defer cancel()
	err = s.apiKeys.CreateAPIKey(ctx, s.sessionProof(ctx, account), key, hash)
	s.auditAuthority(r, "api_key.create", apiKeyResource(key.ID), "", err)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusCreated, createdAPIKeyResponse{Key: secret, APIKey: apiKeyDTO(key, s.clockNow())})
}

func (request createAPIKeyRequest) problems() []httputil.FieldError {
	var fields []httputil.FieldError
	if !core.ValidAPIKeyName(request.Name) {
		fields = append(fields, httputil.FieldError{Field: "name", Code: "invalid", Message: "must be 1 to 100 bytes without surrounding spaces or control characters"})
	}
	if _, known := apiKeyLifetimes[request.Lifetime]; !known {
		fields = append(fields, httputil.FieldError{Field: "lifetime", Code: "invalid", Message: "must be 30d, 90d, 1y, or never"})
	}
	return fields
}

func newAPIKey(accountID string, request createAPIKeyRequest, now time.Time) (core.APIKey, error) {
	id, err := core.NewID()
	if err != nil {
		return core.APIKey{}, err
	}
	key := core.APIKey{ID: id, AccountID: accountID, Name: request.Name, CreatedAt: core.NormalizeTime(now)}
	if lifetime := apiKeyLifetimes[request.Lifetime]; lifetime.years+lifetime.days > 0 {
		expires := key.CreatedAt.AddDate(lifetime.years, 0, lifetime.days)
		key.ExpiresAt = &expires
	}
	return key, nil
}

func (s *Server) handleOwnAPIKeys(w http.ResponseWriter, r *http.Request) {
	account, _ := accountFrom(r.Context())
	s.writeAPIKeys(w, r, account.ID)
}

func (s *Server) handleAccountAPIKeys(w http.ResponseWriter, r *http.Request) {
	if accountID, ok := s.uuidPathValue(w, r, "id"); ok {
		s.writeAPIKeys(w, r, accountID)
	}
}

func (s *Server) writeAPIKeys(w http.ResponseWriter, r *http.Request, accountID string) {
	actor, _ := accountFrom(r.Context())
	keys, err := s.apiKeys.ListAPIKeys(r.Context(), actor.ID, accountID)
	if err != nil {
		s.auditAuthority(r, "api_key.list", accountResource(accountID), "", err)
		writeError(w, r, s.logger, err)
		return
	}
	response := apiKeysResponse{Items: make([]apiKeyResponse, 0, len(keys))}
	for _, key := range keys {
		response.Items = append(response.Items, apiKeyDTO(key, s.clockNow()))
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

func (s *Server) handleRevokeOwnAPIKey(w http.ResponseWriter, r *http.Request) {
	account, _ := accountFrom(r.Context())
	s.revokeAPIKey(w, r, account.ID, "id")
}

func (s *Server) handleRevokeAccountAPIKey(w http.ResponseWriter, r *http.Request) {
	if accountID, ok := s.uuidPathValue(w, r, "id"); ok {
		s.revokeAPIKey(w, r, accountID, "key_id")
	}
}

func (s *Server) revokeAPIKey(w http.ResponseWriter, r *http.Request, accountID, parameter string) {
	keyID, ok := s.uuidPathValue(w, r, parameter)
	if !ok {
		return
	}
	actor, _ := accountFrom(r.Context())
	err := s.apiKeys.RevokeAPIKey(r.Context(), actor.ID, accountID, keyID)
	s.auditAuthority(r, "api_key.revoke", apiKeyResource(keyID), "", err)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func apiKeyDTO(key core.APIKey, now time.Time) apiKeyResponse {
	return apiKeyResponse{ID: key.ID, Name: key.Name, CreatedAt: key.CreatedAt, ExpiresAt: key.ExpiresAt, Expired: key.Ended(now)}
}

// apiKeyResource names a key in the security log by its ID. An unknown key has none,
// and its value must never get there.
func apiKeyResource(id string) string {
	if id == "" {
		return "api_key:unknown"
	}
	return "api_key:" + id
}

func (s *Server) emitAPIKeyAudit(r *http.Request, actor, action, resource string, result telemetry.AuditResult, reason string) {
	if actor == "" {
		actor = "anonymous"
	}
	s.emitAuthAudit(r, actor, action, resource, result, reason, clientIP(r, s.trustedProxyCIDRs))
}
