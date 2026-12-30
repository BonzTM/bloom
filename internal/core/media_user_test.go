package core_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

func TestGuardMediaUserChangeRefusesAdministrators(t *testing.T) {
	if err := core.GuardMediaUserChange(true); !errors.Is(err, core.ErrMediaUserAdministrator) {
		t.Fatalf("administrator guard = %v", err)
	}
	if err := core.GuardMediaUserChange(false); err != nil {
		t.Fatalf("user guard = %v", err)
	}
}

func TestMediaUserPolicyChangeValidate(t *testing.T) {
	libraries := func(all bool, ids ...string) core.MediaUserPolicyChange {
		return core.MediaUserPolicyChange{Libraries: &core.MediaUserLibraryAccess{All: all, IDs: ids}}
	}
	limits := func(value core.MediaUserLimits) core.MediaUserPolicyChange {
		return core.MediaUserPolicyChange{Limits: value}
	}
	for name, testCase := range map[string]struct {
		change core.MediaUserPolicyChange
		valid  bool
	}{
		"no libraries":         {libraries(false), true},
		"all libraries":        {libraries(true), true},
		"all with a selection": {libraries(true, "a"), false},
		"duplicate library":    {libraries(false, "a", "a"), false},
		"no session limit":     {limits(core.MediaUserLimits{MaxActiveSessions: new(0)}), true},
		"too many sessions":    {limits(core.MediaUserLimits{MaxActiveSessions: new(core.MaxMediaUserSessions + 1)}), false},
		"negative sessions":    {limits(core.MediaUserLimits{MaxActiveSessions: new(-1)}), false},
		"no bitrate limit":     {limits(core.MediaUserLimits{RemoteBitrateLimit: new(int64(0))}), true},
		"unusable bitrate":     {limits(core.MediaUserLimits{RemoteBitrateLimit: new(int64(8))}), false},
		"bitrate over int32":   {limits(core.MediaUserLimits{RemoteBitrateLimit: new(int64(core.MaxMediaUserBitrate + 1))}), false},
	} {
		if err := testCase.change.Validate(); (err == nil) != testCase.valid {
			t.Errorf("%s: Validate = %v, want valid %v", name, err, testCase.valid)
		}
	}
}

func TestManagedMediaUserWithChangeKeepsUntouchedFacts(t *testing.T) {
	user := core.ManagedMediaUser{
		ID: "u", Name: "sam", AllowDownloads: true, AllowLiveTV: true, MaxActiveSessions: 2,
		Libraries: core.MediaUserLibraryAccess{All: true},
	}
	got := user.WithChange(core.MediaUserPolicyChange{
		Disabled: new(true), Libraries: &core.MediaUserLibraryAccess{IDs: []string{"a"}},
		Limits: core.MediaUserLimits{AllowDownloads: new(false), RemoteBitrateLimit: new(int64(1_000_000))},
	})
	if !got.Disabled || got.AllowDownloads || !got.AllowLiveTV || got.MaxActiveSessions != 2 ||
		got.RemoteBitrateLimit != 1_000_000 || got.Libraries.All || !slices.Equal(got.Libraries.IDs, []string{"a"}) {
		t.Fatalf("changed user = %+v", got)
	}
	if user.Disabled || !user.Libraries.All {
		t.Fatalf("original user changed: %+v", user)
	}
}
