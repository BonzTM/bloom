package http

import (
	"context"
	"net/http"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

type createAccountRequest struct {
	Username string   `json:"username"`
	Password string   `json:"password"`
	RoleIDs  []string `json:"role_ids"`
}

type updateAccountRequest struct {
	Disabled *bool `json:"disabled"`
}

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[createAccountRequest](s, w, r)
	if !ok {
		return
	}
	if fields := validateRoleIDs(request.RoleIDs); len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	account, ok := s.hashManagedAccount(w, r, request)
	if !ok {
		return
	}
	actor, _ := accountFrom(r.Context())
	roles, err := s.accountManager.CreateManagedAccount(r.Context(), actor.ID, account, request.RoleIDs)
	if err != nil {
		s.auditAuthority(r, "account.create", "account:unresolved", "", err)
		s.writeAuthorityError(w, r, err)
		return
	}
	s.auditAuthority(r, "account.create", accountResource(account.ID), "", nil)
	for _, role := range roles {
		s.auditAuthority(r, telemetry.AuditActionRoleAssign, accountResource(account.ID), role.Name, nil)
	}
	s.writeAdminAccount(w, r, http.StatusCreated, account.ID)
}

// hashManagedAccount shares the password-hashing slots with sign-in, because
// each hash uses a fixed, large amount of memory.
func (s *Server) hashManagedAccount(
	w http.ResponseWriter, r *http.Request, request createAccountRequest,
) (core.Account, bool) {
	if !s.acquirePasswordVerification() {
		w.Header().Set("Retry-After", "1")
		writeError(w, r, s.logger, errAuthenticationBusy)
		return core.Account{}, false
	}
	defer s.releasePasswordVerification()
	account, err := core.NewManagedAccount(request.Username, request.Password, s.clockNow())
	if err != nil {
		s.writeAuthorityError(w, r, err)
		return core.Account{}, false
	}
	return account, true
}

func validateRoleIDs(roleIDs []string) []httputil.FieldError {
	invalid := []httputil.FieldError{{Field: "role_ids", Code: "invalid", Message: "must list at most 25 role ids"}}
	if len(roleIDs) > core.MaxManualAccountRoles {
		return invalid
	}
	for _, id := range roleIDs {
		if !core.ValidID(id) {
			return invalid
		}
	}
	return nil
}

func (s *Server) writeAdminAccount(w http.ResponseWriter, r *http.Request, status int, id string) {
	account, err := s.accountAdmin.GetAdminAccount(r.Context(), id)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	caller, _ := accountFrom(r.Context())
	writeJSON(w, r, s.logger, status, adminAccountDTO(account, caller.ID))
}

func (s *Server) handleUpdateAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := s.uuidPathValue(w, r, "id")
	if !ok {
		return
	}
	request, ok := decodeRequest[updateAccountRequest](s, w, r)
	if !ok {
		return
	}
	if request.Disabled == nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "disabled", Code: "required", Message: "must be true or false"}})
		return
	}
	action := "account.enable"
	if *request.Disabled {
		action = "account.disable"
	}
	actor, _ := accountFrom(r.Context())
	err := s.accountManager.SetAccountDisabled(r.Context(), actor.ID, id, *request.Disabled)
	s.auditAuthority(r, action, accountResource(id), "", err)
	if err != nil {
		s.writeAuthorityError(w, r, err)
		return
	}
	s.writeAdminAccount(w, r, http.StatusOK, id)
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := s.uuidPathValue(w, r, "id")
	if !ok {
		return
	}
	actor, _ := accountFrom(r.Context())
	err := s.accountManager.DeleteAccount(r.Context(), actor.ID, id)
	s.auditAuthority(r, "account.delete", accountResource(id), "", err)
	if err != nil {
		s.writeAuthorityError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAssignAccountRole(w http.ResponseWriter, r *http.Request) {
	s.changeAccountRole(w, r, telemetry.AuditActionRoleAssign, s.accountRoles.AssignRole)
}

func (s *Server) handleRemoveAccountRole(w http.ResponseWriter, r *http.Request) {
	s.changeAccountRole(w, r, telemetry.AuditActionRoleRemove, s.accountRoles.RemoveRole)
}

func (s *Server) changeAccountRole(
	w http.ResponseWriter, r *http.Request, action string, change accountRoleChange,
) {
	accountID, ok := s.uuidPathValue(w, r, "id")
	if !ok {
		return
	}
	roleID, ok := s.uuidPathValue(w, r, "role_id")
	if !ok {
		return
	}
	actor, _ := accountFrom(r.Context())
	role, _, err := change(r.Context(), actor.ID, accountID, roleID)
	s.auditAuthority(r, action, accountResource(accountID), role.Name, err)
	if err != nil {
		s.writeAuthorityError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type accountRoleChange func(ctx context.Context, actorID, accountID, roleID string) (core.Role, bool, error)
