package http

import (
	"net/http"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

type roleRequest struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Permissions []core.Permission `json:"permissions"`
}

func (s *Server) handleCreateRole(w http.ResponseWriter, r *http.Request) {
	request, ok := s.decodeRole(w, r)
	if !ok {
		return
	}
	actor, _ := accountFrom(r.Context())
	role, err := s.roleManager.CreateRole(r.Context(), actor.ID, core.RoleChange(request), s.clockNow())
	if err != nil {
		s.auditAuthority(r, "role.create", "role:unresolved", request.Name, err)
		s.writeAuthorityError(w, r, err)
		return
	}
	s.auditAuthority(r, "role.create", "role:"+role.ID, role.Name, nil)
	writeJSON(w, r, s.logger, http.StatusCreated, roleDTO(role))
}

func (s *Server) handleUpdateRole(w http.ResponseWriter, r *http.Request) {
	id, ok := s.uuidPathValue(w, r, "id")
	if !ok {
		return
	}
	request, ok := s.decodeRole(w, r)
	if !ok {
		return
	}
	actor, _ := accountFrom(r.Context())
	role, err := s.roleManager.UpdateRole(r.Context(), actor.ID, id, core.RoleChange(request))
	s.auditAuthority(r, "role.update", "role:"+id, request.Name, err)
	if err != nil {
		s.writeAuthorityError(w, r, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, roleDTO(role))
}

func (s *Server) handleDeleteRole(w http.ResponseWriter, r *http.Request) {
	id, ok := s.uuidPathValue(w, r, "id")
	if !ok {
		return
	}
	actor, _ := accountFrom(r.Context())
	role, err := s.roleManager.DeleteRole(r.Context(), actor.ID, id)
	s.auditAuthority(r, "role.delete", "role:"+id, role.Name, err)
	if err != nil {
		s.writeAuthorityError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decodeRole also validates the name before it can reach an audit event.
func (s *Server) decodeRole(w http.ResponseWriter, r *http.Request) (roleRequest, bool) {
	request, ok := decodeRequest[roleRequest](s, w, r)
	if !ok {
		return roleRequest{}, false
	}
	if err := core.RoleChange(request).Validate(); err != nil {
		s.writeAuthorityError(w, r, err)
		return roleRequest{}, false
	}
	return request, true
}

func (s *Server) uuidPathValue(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	value := r.PathValue(name)
	if core.ValidID(value) {
		return value, true
	}
	s.writeValidation(w, r, []httputil.FieldError{{Field: name, Code: "invalid", Message: "must be a valid UUID"}})
	return "", false
}

// auditAuthority records one change, or refused change, to who may do what.
func (s *Server) auditAuthority(r *http.Request, action, resource, role string, err error) {
	actor, _ := accountFrom(r.Context())
	event := telemetry.AuditEvent{
		Actor: actor.ID, Action: action, Resource: resource, Role: role, Result: telemetry.AuditSuccess, Reason: "changed",
		Source: clientIP(r, s.trustedProxyCIDRs), RequestID: requestIDFrom(r.Context()),
	}
	if err != nil {
		event.Result, event.Reason = telemetry.AuditFailure, authorityFailureReason(err)
	}
	s.emitAudit(r, event)
}
