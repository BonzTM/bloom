package core

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAuthorizeGrantCountsDerivedPermissions(t *testing.T) {
	actor := Authority{AccountID: "a", Permissions: []Permission{PermissionRequestsReadOwn}}
	if err := AuthorizeGrant(actor, []Permission{PermissionRequestsReadOwn}); !errors.Is(err, ErrPermissionNotHeld) {
		t.Fatalf("grant that also confers a derived permission = %v", err)
	}
	actor.Permissions = DerivedPermissions(actor.Permissions)
	if err := AuthorizeGrant(actor, []Permission{PermissionRequestsReadOwn}); err != nil {
		t.Fatalf("grant of held permissions = %v", err)
	}
}

func TestAuthorizeAccountChange(t *testing.T) {
	strong := Authority{AccountID: "strong", Permissions: []Permission{PermissionUsersManage, PermissionAdminRoles}}
	weak := Authority{AccountID: "weak", Permissions: []Permission{PermissionUsersManage}}
	for _, test := range []struct {
		name          string
		actor, target Authority
		want          error
	}{
		{"stronger actor", strong, weak, nil},
		{"weaker actor", weak, strong, ErrPermissionNotHeld},
		{"own account", weak, weak, nil},
	} {
		if err := AuthorizeAccountChange(test.actor, test.target); !errors.Is(err, test.want) {
			t.Errorf("%s = %v, want %v", test.name, err, test.want)
		}
	}
}

func TestCheckRoleAdministratorsRemain(t *testing.T) {
	for _, test := range []struct {
		before, after int64
		want          error
	}{{1, 0, ErrLastRoleAdministrator}, {2, 1, nil}, {0, 0, nil}} {
		if err := CheckRoleAdministratorsRemain(test.before, test.after); !errors.Is(err, test.want) {
			t.Errorf("%d to %d = %v, want %v", test.before, test.after, err, test.want)
		}
	}
}

func TestAccountMediaUserStates(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	later := now.Add(time.Second)
	const match, admin = AccountMediaUserSourceMatch, AccountMediaUserSourceAdmin
	for name, test := range map[string]struct {
		link                   AccountMediaUser
		signIn, serves, yields bool
	}{
		"match, trusted":              {AccountMediaUser{Source: match, UpdatedAt: now, MatchTrusted: true}, false, true, true},
		"match, not trusted":          {AccountMediaUser{Source: match, UpdatedAt: now}, false, false, true},
		"match, proven":               {AccountMediaUser{Source: match, UpdatedAt: now, SignInAuthorizedAt: &now}, true, true, false},
		"administrator":               {AccountMediaUser{Source: admin, UpdatedAt: now, SignInAuthorizedAt: &now}, true, true, false},
		"administrator, before":       {AccountMediaUser{Source: admin, UpdatedAt: now}, false, true, false},
		"rewritten by older binary":   {AccountMediaUser{Source: admin, UpdatedAt: later, SignInAuthorizedAt: &now}, false, true, false},
		"removed by administrator":    {AccountMediaUser{Source: admin, UpdatedAt: later, SignInAuthorizedAt: &now, SuppressedAt: &later}, false, false, false},
		"proven match, admin removed": {AccountMediaUser{Source: match, UpdatedAt: later, SignInAuthorizedAt: &now, SuppressedAt: &later}, false, false, false},
		"removed by holder":           {AccountMediaUser{Source: admin, UpdatedAt: later, SignInAuthorizedAt: &now, SuppressedAt: &later, HolderRemovedAt: &later}, false, false, true},
		"removed again later":         {AccountMediaUser{Source: admin, UpdatedAt: later, SuppressedAt: &later, HolderRemovedAt: &now}, false, false, false},
	} {
		if got := test.link.AllowsSignIn(); got != test.signIn {
			t.Errorf("%s: AllowsSignIn = %v", name, got)
		}
		if got := test.link.ServesData(); got != test.serves {
			t.Errorf("%s: ServesData = %v", name, got)
		}
		if got := test.link.YieldsToProof(); got != test.yields {
			t.Errorf("%s: YieldsToProof = %v", name, got)
		}
	}
}

// Two people whose names only look alike after cleaning must not collide.
func TestMediaUsernameMarksEveryChangeBeyondLetterCase(t *testing.T) {
	seen := make(map[string]string)
	for name, want := range map[string]string{"mia.w": "mia.w", "OWNER": "owner", "mia_wong": "mia_wong", "mia-wong": "mia-wong"} {
		got, err := MediaUsername(name, "key")
		if err != nil || got != want {
			t.Errorf("MediaUsername(%q) = %q, %v, want %q", name, got, err, want)
		}
		seen[got] = name
	}
	for _, name := range []string{"Mia Wong", "mia+wong", "\uff4d\uff49\uff41-wong", "Jo", "💡", "..", strings.Repeat("é", 32) + " x"} {
		got, err := MediaUsername(name, "key-"+name)
		if err != nil {
			t.Errorf("MediaUsername(%q): %v", name, err)
			continue
		}
		if key, keyErr := UsernameKey(got); keyErr != nil || key != got {
			t.Errorf("MediaUsername(%q) = %q is not canonical: %v", name, got, keyErr)
		}
		if other, taken := seen[got]; taken {
			t.Errorf("%q and %q share the username %q", name, other, got)
		}
		seen[got] = name
	}
}

func TestRoleChangeValidate(t *testing.T) {
	valid := RoleChange{Name: "Viewers", Permissions: []Permission{PermissionStatsReadOwn}}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid role: %v", err)
	}
	for name, change := range map[string]RoleChange{
		"blank name":           {Name: " "},
		"long description":     {Name: "x", Description: strings.Repeat("a", MaxRoleDescriptionBytes+1)},
		"control character":    {Name: "x", Description: "a\nb"},
		"unknown permission":   {Name: "x", Permissions: []Permission{"root"}},
		"duplicate permission": {Name: "x", Permissions: []Permission{PermissionStatsReadOwn, PermissionStatsReadOwn}},
	} {
		if err := change.Validate(); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s = %v", name, err)
		}
	}
}
