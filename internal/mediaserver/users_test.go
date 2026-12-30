package mediaserver

import (
	"context"
	"errors"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// bareAdapter advertises capabilities it may not implement.
type bareAdapter struct{ capabilities core.Capabilities }

func (bareAdapter) Probe(context.Context) (core.ServerInfo, error)        { return core.ServerInfo{}, nil }
func (bareAdapter) ListLibraries(context.Context) ([]core.Library, error) { return nil, nil }
func (a bareAdapter) Capabilities() core.Capabilities                     { return a.capabilities }

// managedAdapter implements user management.
type managedAdapter struct {
	bareAdapter
	writes *int
}

func (a managedAdapter) ListManagedUsers(context.Context) (core.ManagedMediaUsers, error) {
	return core.ManagedMediaUsers{}, nil
}

func (a managedAdapter) FindManagedUser(context.Context, string) (core.ManagedMediaUser, bool, error) {
	return core.ManagedMediaUser{}, false, nil
}

func (a managedAdapter) UpdateUserPolicy(context.Context, string, core.MediaUserPolicyChange) error {
	*a.writes++
	return nil
}

func (a managedAdapter) DeleteUser(context.Context, string) error { *a.writes++; return nil }

func (a managedAdapter) SetUserPassword(context.Context, string, string) error {
	*a.writes++
	return nil
}

func userOperations(service *Service, id string) map[string]func(context.Context) error {
	return map[string]func(context.Context) error{
		"list": func(ctx context.Context) error { _, err := service.ManagedUsers(ctx, id); return err },
		"policy": func(ctx context.Context) error {
			return service.UpdateUserPolicy(ctx, id, "user", core.MediaUserPolicyChange{})
		},
		"delete":   func(ctx context.Context) error { return service.DeleteUser(ctx, id, "user") },
		"password": func(ctx context.Context) error { return service.SetUserPassword(ctx, id, "user", "secret") },
	}
}

func TestUserOperationsAreCapabilityGated(t *testing.T) {
	all := core.Capabilities{ManageUsers: true, SetPassword: true}
	for name, testCase := range map[string]struct {
		adapter   core.MediaServerAdapter
		supported bool
	}{
		"advertised and implemented":     {managedAdapter{bareAdapter{all}, new(int)}, true},
		"implemented but not advertised": {managedAdapter{bareAdapter{}, new(int)}, false},
		"advertised but not implemented": {bareAdapter{all}, false},
	} {
		service, id := newUserTestService(t, testCase.adapter)
		for operation, run := range userOperations(service, id) {
			err := run(t.Context())
			if testCase.supported && err != nil {
				t.Errorf("%s/%s: %v", name, operation, err)
			}
			if !testCase.supported && !errors.Is(err, core.ErrMediaUserManagementUnsupported) {
				t.Errorf("%s/%s error = %v, want unsupported", name, operation, err)
			}
		}
		if adapter, ok := testCase.adapter.(managedAdapter); ok && !testCase.supported && *adapter.writes != 0 {
			t.Errorf("%s: %d writes reached the adapter", name, *adapter.writes)
		}
	}
}

func TestManagedUserReportsMissingUser(t *testing.T) {
	adapter := managedAdapter{bareAdapter{core.Capabilities{ManageUsers: true}}, new(int)}
	service, id := newUserTestService(t, adapter)
	if _, err := service.ManagedUser(t.Context(), id, "user"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("ManagedUser = %v, want not found", err)
	}
}

func newUserTestService(t *testing.T, adapter core.MediaServerAdapter) (*Service, string) {
	t.Helper()
	store, service := newTestService(t, fixedAdapterFactory{adapter: adapter})
	seedEncryptedRecord(t, store, service)
	return service, store.records[0].ID
}
