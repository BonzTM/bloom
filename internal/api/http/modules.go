package http

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/moduleswitch"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// moduleSwitches turns modules on and off. *moduleswitch.Service satisfies it.
type moduleSwitches interface {
	List(ctx context.Context) ([]core.SwitchedModule, error)
	Enabled(ctx context.Context, name string) (bool, error)
	Switch(ctx context.Context, name string, on bool) (moduleswitch.Switched, error)
	Settle(ctx context.Context, name string, state core.ModuleState) (core.SwitchedModule, error)
	SettleTime() time.Duration
}

// moduleAnswerReserve is the time to read and write the answer after the wait.
const moduleAnswerReserve = 15 * time.Second

type switchModuleRequest struct {
	Enabled *bool `json:"enabled"`
}

type moduleResponse struct {
	Name      string            `json:"name"`
	Enabled   bool              `json:"enabled"`
	Status    core.ModuleStatus `json:"status,omitempty"`
	Missing   []string          `json:"missing,omitempty"`
	ChangedAt *time.Time        `json:"changed_at,omitempty"`
}

type modulesResponse struct {
	Items []moduleResponse `json:"items"`
}

// moduleReaders are the permissions that open a page of a module with a switch. Their holders
// must know whether the module is on, because its page is in the menu only then.
func moduleReaders() []core.Permission {
	return []core.Permission{core.PermissionAdminSettings, core.PermissionReleasesSearch, core.PermissionDownloadsManage}
}

// SwitchedRoutes returns the routes of a module with a switch. While the module is off,
// each one answers 404 with module_disabled to everybody who is signed in.
func SwitchedRoutes(module string, routes []Route) []Route {
	switched := slices.Clone(routes)
	for index := range switched {
		switched[index].module = module
	}
	return switched
}

// requireModule comes after the session and before the permission, so that a module that
// is off looks the same for everybody.
func (s *Server) requireModule(module string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enabled, err := s.modules.Enabled(r.Context(), module)
		if err == nil && !enabled {
			err = core.ErrModuleOff
		}
		if err != nil {
			writeError(w, r, s.logger, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleListModules(w http.ResponseWriter, r *http.Request) {
	modules, err := s.modules.List(r.Context())
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	permissions, _ := permissionsFrom(r.Context())
	response := modulesResponse{Items: make([]moduleResponse, 0, len(modules))}
	for _, module := range modules {
		if slices.Contains(permissions, core.PermissionAdminSettings) {
			response.Items = append(response.Items, moduleResponse(module))
		} else {
			response.Items = append(response.Items, moduleResponse{Name: module.Name, Enabled: module.Enabled && len(module.Missing) == 0})
		}
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

// handleSwitchModule answers only after every process knows the change (ADR 0013). The
// security log has the change before that, because the person can leave.
func (s *Server) handleSwitchModule(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[switchModuleRequest](s, w, r)
	if !ok {
		return
	}
	if request.Enabled == nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "enabled", Code: "required", Message: "must be true or false"}})
		return
	}
	// The wait must not run into BLOOM_HTTP_WRITE_TIMEOUT.
	if err := setTransferDeadline(w, s.modules.SettleTime()+moduleAnswerReserve, false); err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	name := r.PathValue("name")
	switched, err := s.modules.Switch(r.Context(), name, *request.Enabled)
	s.auditModule(r, name, *request.Enabled, switched.Changed, err)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	module, err := s.modules.Settle(r.Context(), name, switched.State)
	if r.Context().Err() != nil {
		return // The change is stored and in the security log, and nobody waits for the answer.
	}
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, moduleResponse(module))
}

func (s *Server) auditModule(r *http.Request, name string, on, changed bool, err error) {
	account, _ := accountFrom(r.Context())
	event := telemetry.AuditEvent{
		Actor: account.ID, Action: "module.disable", Resource: "module:" + name,
		Result: telemetry.AuditSuccess, Reason: "changed",
		Source: clientIP(r, s.trustedProxyCIDRs), RequestID: requestIDFrom(r.Context()),
	}
	if on {
		event.Action = "module.enable"
	}
	_, inTheWay := errors.AsType[*core.ModuleDependencyError](err)
	switch {
	case errors.Is(err, core.ErrNotFound): // The name can be any text.
		event.Resource, event.Result, event.Reason = auditResourceModules, telemetry.AuditFailure, "not_found"
	case inTheWay:
		_, event.Reason = errorClass(err)
		event.Result = telemetry.AuditFailure
	case err != nil:
		event.Result, event.Reason = telemetry.AuditFailure, "failed"
	case !changed:
		event.Reason = "unchanged"
	}
	s.emitAudit(r, event)
}
